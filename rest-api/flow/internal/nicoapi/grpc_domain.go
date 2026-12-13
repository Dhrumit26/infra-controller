// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package nicoapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"

	corev1 "github.com/NVIDIA/infra-controller/rest-api/proto/core/gen/v1"
)

// GetNVLinkDomains lists every Core Domain declaration and reads its details.
// A Domain removed between the two calls is omitted, as a later snapshot would
// omit it. Each call gets its own timeout.
func (c *grpcClient) GetNVLinkDomains(ctx context.Context) ([]NVLinkDomain, error) {
	idsCtx, idsCancel := context.WithTimeout(ctx, c.grpcTimeout)
	idsResponse, err := c.gclient.FindNvLinkDomainIds(idsCtx, &corev1.NvLinkDomainSearchFilter{})
	idsCancel()
	if err != nil {
		return nil, fmt.Errorf("FindNvLinkDomainIds: %w", err)
	}
	ids := make([]string, 0, len(idsResponse.GetIds()))
	for _, id := range idsResponse.GetIds() {
		ids = append(ids, id.GetValue())
	}

	detailsCtx, detailsCancel := context.WithTimeout(ctx, c.grpcTimeout)
	defer detailsCancel()
	domains := make([]NVLinkDomain, 0, len(ids))
	err = visitFindByIDBatchesWithValidator(detailsCtx, "FindNvLinkDomainsByIds", c.gclient.loadMaxFindByIDs, ids,
		func(ctx context.Context, batch []string) ([]*corev1.NvLinkDomain, error) {
			request := &corev1.NvLinkDomainsByIdsRequest{Ids: make([]*corev1.UUID, 0, len(batch))}
			for _, id := range batch {
				request.Ids = append(request.Ids, &corev1.UUID{Value: id})
			}
			response, err := c.gclient.FindNvLinkDomainsByIds(ctx, request)
			if err != nil {
				return nil, err
			}
			return response.GetDomains(), nil
		},
		func(domain *corev1.NvLinkDomain) string { return domain.GetId().GetValue() },
		validateByIDsPartialResponse,
		func(batch []*corev1.NvLinkDomain) error {
			for _, domain := range batch {
				converted, err := nvLinkDomainFromCore(domain)
				if err != nil {
					return err
				}
				domains = append(domains, converted)
			}
			return nil
		})
	if err != nil {
		return nil, fmt.Errorf("FindNvLinkDomainsByIds: %w", err)
	}
	return domains, nil
}

// GetNVLinkDomain reads one Domain, preserving Core's status code.
func (c *grpcClient) GetNVLinkDomain(ctx context.Context, id uuid.UUID) (*NVLinkDomain, error) {
	ctx, cancel := context.WithTimeout(ctx, c.grpcTimeout)
	defer cancel()
	domain, err := c.gclient.GetNvLinkDomain(ctx, &corev1.NvLinkDomainRequest{Id: &corev1.UUID{Value: id.String()}})
	if err != nil {
		return nil, err
	}
	converted, err := nvLinkDomainFromCore(domain)
	if err != nil {
		return nil, err
	}
	return &converted, nil
}

// DeleteNVLinkDomain asks Core to delete a Domain, preserving Core's status code.
func (c *grpcClient) DeleteNVLinkDomain(ctx context.Context, id uuid.UUID) error {
	ctx, cancel := context.WithTimeout(ctx, c.grpcTimeout)
	defer cancel()
	_, err := c.gclient.DeleteNvLinkDomain(ctx, &corev1.NvLinkDomainRequest{Id: &corev1.UUID{Value: id.String()}})
	return err
}

// nvLinkDomainFromCore rejects declarations Core's own validation forbids, so
// Flow never reports or targets a malformed Domain.
func nvLinkDomainFromCore(domain *corev1.NvLinkDomain) (NVLinkDomain, error) {
	id, err := uuid.Parse(domain.GetId().GetValue())
	if err != nil || id == uuid.Nil {
		return NVLinkDomain{}, fmt.Errorf("NVLink domain has invalid ID %q", domain.GetId().GetValue())
	}
	result := NVLinkDomain{
		ID:                id,
		RackGroupID:       domain.GetRackGroupId().GetId(),
		ComputeMachineIDs: []string{},
		SwitchIDs:         []string{},
	}
	if domain.Name != nil {
		name := domain.GetName()
		result.Name = &name
	}
	if result.RackGroupID == "" {
		return NVLinkDomain{}, fmt.Errorf("NVLink domain %s has no rack group", id)
	}
	for _, member := range domain.GetMembers() {
		if member.RackIndex == nil || member.SlotIndex == nil || member.GetComponentType() == "" {
			return NVLinkDomain{}, fmt.Errorf("NVLink domain %s has an incomplete member position", id)
		}
		result.Members = append(result.Members, NVLinkDomainMember{
			RackIndex:     member.GetRackIndex(),
			SlotIndex:     member.GetSlotIndex(),
			ComponentType: member.GetComponentType(),
		})
	}
	if deleted := domain.GetDeleted(); deleted != nil {
		deletedAt := deleted.AsTime()
		result.DeletionRequestedAt = &deletedAt
	}
	for _, machineID := range domain.GetStatus().GetComputeMachineIds() {
		result.ComputeMachineIDs = append(result.ComputeMachineIDs, machineID.GetId())
	}
	for _, switchID := range domain.GetStatus().GetSwitchIds() {
		result.SwitchIDs = append(result.SwitchIDs, switchID.GetId())
	}
	lifecycle := domain.GetStatus().GetLifecycle()
	if lifecycle == nil {
		return result, nil
	}
	// Core serializes NvLinkDomainState with a "state" tag, e.g. {"state":"error","cause":"..."}.
	var state struct {
		State string  `json:"state"`
		Cause *string `json:"cause"`
	}
	if err := json.Unmarshal([]byte(lifecycle.GetState()), &state); err != nil || state.State == "" {
		return NVLinkDomain{}, errors.Join(fmt.Errorf("NVLink domain %s has invalid lifecycle state %q", id, lifecycle.GetState()), err)
	}
	result.LifecycleState = &state.State
	reason := lifecycle.GetStateReason()
	switch {
	case state.State == "error" && state.Cause != nil:
		result.LifecycleError = state.Cause
	case reason.GetOutcome() == corev1.ControllerStateOutcome_ERROR && reason.GetOutcomeMsg() != "":
		message := reason.GetOutcomeMsg()
		result.LifecycleError = &message
	}
	return result, nil
}
