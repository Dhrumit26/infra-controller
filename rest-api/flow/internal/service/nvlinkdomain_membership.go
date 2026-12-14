// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package service

import (
	"bytes"
	"context"
	"maps"
	"slices"

	"github.com/google/uuid"

	"github.com/NVIDIA/infra-controller/rest-api/flow/internal/converter/protobuf"
	pb "github.com/NVIDIA/infra-controller/rest-api/flow/pkg/proto/v1"
)

// populateDerivedFields attaches Task-derived and Core NVLink Domain data to
// the returned racks and components.
func (rs *FlowServerImpl) populateDerivedFields(
	ctx context.Context,
	racks []*pb.Rack,
	components []*pb.Component,
) error {
	if err := rs.populateTaskDerivedFields(ctx, racks, components); err != nil {
		return err
	}
	return rs.populateNVLinkDomains(ctx, racks, components)
}

// populateNVLinkDomains sets the Core NVLink Domains of the returned racks and
// components. A component belongs to the Domain whose discovered members
// include it; a rack belongs to every Domain with a member in it. The fields
// stay empty without a Core client.
func (rs *FlowServerImpl) populateNVLinkDomains(
	ctx context.Context,
	racks []*pb.Rack,
	components []*pb.Component,
) error {
	allComponents := slices.Clone(components)
	for _, r := range racks {
		if r != nil {
			allComponents = append(allComponents, r.GetComponents()...)
		}
	}
	for _, r := range racks {
		if r != nil {
			r.NvlDomainIds, r.NvlDomainExternalIds = nil, nil
		}
	}
	for _, c := range allComponents {
		if c != nil {
			c.NvlDomainId, c.NvlDomainExternalId = nil, nil
		}
	}
	if rs.nvLinkDomains == nil || (len(racks) == 0 && len(allComponents) == 0) {
		return nil
	}

	domains, err := rs.nvLinkDomains.GetNVLinkDomains(ctx)
	if err != nil {
		return err
	}
	memberDomain := make(map[string]uuid.UUID)
	for _, domain := range domains {
		for _, id := range slices.Concat(domain.ComputeMachineIDs, domain.SwitchIDs) {
			memberDomain[id] = domain.ID
		}
	}

	for _, c := range allComponents {
		if c == nil {
			continue
		}
		if id, ok := memberDomain[c.GetComponentId()]; ok {
			c.NvlDomainId = protobuf.UUIDTo(id)
			externalID := id.String()
			c.NvlDomainExternalId = &externalID
		}
	}

	if len(racks) == 0 || len(memberDomain) == 0 {
		return nil
	}
	members, err := rs.inventoryManager.GetComponentsByExternalIDs(ctx, slices.Collect(maps.Keys(memberDomain)))
	if err != nil {
		return err
	}
	rackDomains := make(map[uuid.UUID][]uuid.UUID)
	for _, member := range members {
		if member == nil || member.RackID == uuid.Nil {
			continue
		}
		domainID := memberDomain[member.ComponentID]
		if !slices.Contains(rackDomains[member.RackID], domainID) {
			rackDomains[member.RackID] = append(rackDomains[member.RackID], domainID)
		}
	}
	for _, r := range racks {
		if r == nil {
			continue
		}
		ids := rackDomains[protobuf.UUIDFrom(r.GetInfo().GetId())]
		slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
		for _, id := range ids {
			r.NvlDomainIds = append(r.NvlDomainIds, protobuf.UUIDTo(id))
			r.NvlDomainExternalIds = append(r.NvlDomainExternalIds, id.String())
		}
	}
	return nil
}
