// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package resolver

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/NVIDIA/infra-controller/rest-api/flow/internal/nicoapi"
	"github.com/NVIDIA/infra-controller/rest-api/flow/internal/operation"
	identifier "github.com/NVIDIA/infra-controller/rest-api/flow/pkg/common/Identifier"
	"github.com/NVIDIA/infra-controller/rest-api/flow/pkg/common/devicetypes"
	"github.com/NVIDIA/infra-controller/rest-api/flow/pkg/inventoryobjects/component"
)

// NVLinkDomainReader reads NVLink Domains from Core, which owns them.
type NVLinkDomainReader interface {
	GetNVLinkDomain(context.Context, string) (*nicoapi.NVLinkDomain, error)
}

// ComponentsByExternalIDReader finds Flow components by their Core IDs.
type ComponentsByExternalIDReader interface {
	GetComponentsByExternalIDs(context.Context, []string) ([]*component.Component, error)
}

// coreMemberTypes maps Core member component types to Flow component types.
var coreMemberTypes = map[string]devicetypes.ComponentType{
	"Compute": devicetypes.ComponentTypeCompute,
	"Switch":  devicetypes.ComponentTypeNVSwitch,
}

// NVLinkDomainID returns the Core Domain ID an identifier names. A UUID
// identifier names the Domain whose ID is that UUID's text. Core Domain names
// are not unique, so a name alone cannot identify a Domain.
func NVLinkDomainID(id identifier.Identifier) (string, error) {
	if strings.TrimSpace(id.ExternalID) != "" {
		return id.ExternalID, nil
	}
	if id.ID != uuid.Nil {
		return id.ID.String(), nil
	}
	return "", status.Error(codes.InvalidArgument, "NVLink domain must be identified by its ID")
}

// NVLinkDomainComponents returns the Flow components of a Domain's discovered
// member trays. Members Flow has not mirrored yet are omitted. Power shelves
// are shared by every Domain in a rack and are never members.
func NVLinkDomainComponents(
	ctx context.Context,
	inventory ComponentsByExternalIDReader,
	domain *nicoapi.NVLinkDomain,
) ([]*component.Component, error) {
	wantType := make(map[string]devicetypes.ComponentType, len(domain.ComputeMachineIDs)+len(domain.SwitchIDs))
	for _, id := range domain.ComputeMachineIDs {
		wantType[id] = devicetypes.ComponentTypeCompute
	}
	for _, id := range domain.SwitchIDs {
		wantType[id] = devicetypes.ComponentTypeNVSwitch
	}
	if len(wantType) == 0 {
		return nil, nil
	}
	ids := append(slices.Clone(domain.ComputeMachineIDs), domain.SwitchIDs...)
	found, err := inventory.GetComponentsByExternalIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	components := make([]*component.Component, 0, len(found))
	for _, comp := range found {
		if comp != nil && wantType[comp.ComponentID] == comp.Type {
			components = append(components, comp)
		}
	}
	return components, nil
}

// ResolveNVLDomainComponentTargets resolves NVLink Domain targets to their
// member components, filtered by each target's component types.
//
// A Domain is rejected while its deletion is in progress, and whenever a
// declared member has not been discovered by Core or mirrored into Flow, so an
// operation never silently skips a member tray.
func ResolveNVLDomainComponentTargets(
	ctx context.Context,
	domains NVLinkDomainReader,
	inventory ComponentsByExternalIDReader,
	targets []operation.NVLDomainTarget,
) ([]operation.ComponentTarget, error) {
	componentTargets := make([]operation.ComponentTarget, 0)
	if len(targets) > 0 && domains == nil {
		return nil, status.Error(codes.Unavailable, "NVLink domain targets require the NICo provider")
	}
	for domainIndex, target := range targets {
		id, err := NVLinkDomainID(target.Identifier)
		if err != nil {
			return nil, fmt.Errorf("NVLink domain target %d: %w", domainIndex, err)
		}
		domain, err := domains.GetNVLinkDomain(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("NVLink domain target %d: %w", domainIndex, err)
		}
		components, err := NVLinkDomainComponents(ctx, inventory, domain)
		if err != nil {
			return nil, fmt.Errorf("NVLink domain target %d: %w", domainIndex, err)
		}
		if err := checkMembersTargetable(domain, components); err != nil {
			return nil, fmt.Errorf("NVLink domain target %d: %w", domainIndex, err)
		}
		for _, comp := range components {
			if len(target.ComponentTypes) > 0 && !slices.Contains(target.ComponentTypes, comp.Type) {
				continue
			}
			componentTargets = append(componentTargets, operation.ComponentTarget{UUID: comp.Info.ID})
		}
	}
	return componentTargets, nil
}

func checkMembersTargetable(domain *nicoapi.NVLinkDomain, components []*component.Component) error {
	if domain.DeletionRequestedAt != nil {
		return status.Errorf(codes.FailedPrecondition, "NVLink domain %s is being deleted", domain.ID)
	}
	declared := make(map[devicetypes.ComponentType]int)
	for _, member := range domain.Members {
		componentType, ok := coreMemberTypes[member.ComponentType]
		if !ok {
			return status.Errorf(codes.FailedPrecondition, "NVLink domain %s has unsupported member type %q", domain.ID, member.ComponentType)
		}
		declared[componentType]++
	}
	found := make(map[devicetypes.ComponentType]int)
	for _, comp := range components {
		found[comp.Type]++
	}
	for componentType, want := range declared {
		if got := found[componentType]; got != want {
			return status.Errorf(
				codes.FailedPrecondition,
				"NVLink domain %s has %d of %d %s members discovered",
				domain.ID, got, want, devicetypes.ComponentTypeToString(componentType),
			)
		}
	}
	return nil
}
