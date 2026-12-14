// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package service

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/NVIDIA/infra-controller/rest-api/flow/internal/converter/protobuf"
	inventorymanager "github.com/NVIDIA/infra-controller/rest-api/flow/internal/inventory/manager"
	"github.com/NVIDIA/infra-controller/rest-api/flow/internal/nicoapi"
	"github.com/NVIDIA/infra-controller/rest-api/flow/pkg/common/devicetypes"
	"github.com/NVIDIA/infra-controller/rest-api/flow/pkg/inventoryobjects/component"
	"github.com/NVIDIA/infra-controller/rest-api/flow/pkg/inventoryobjects/rack"
	pb "github.com/NVIDIA/infra-controller/rest-api/flow/pkg/proto/v1"
	"github.com/NVIDIA/infra-controller/rest-api/flow/pkg/types"
)

type fakeNVLinkDomainClient struct {
	domains []nicoapi.NVLinkDomain
	err     error
	deleted []uuid.UUID
	// observed maps switch IDs to the NMX-C domain UUID Core reports.
	observed map[string]string
}

func (f *fakeNVLinkDomainClient) FindSwitchNVLinkDomainUUIDs(context.Context, []string) (map[string]string, error) {
	return f.observed, nil
}

func (f *fakeNVLinkDomainClient) GetNVLinkDomains(context.Context) ([]nicoapi.NVLinkDomain, error) {
	return f.domains, f.err
}

func (f *fakeNVLinkDomainClient) GetNVLinkDomain(_ context.Context, id uuid.UUID) (*nicoapi.NVLinkDomain, error) {
	if f.err != nil {
		return nil, f.err
	}
	for i := range f.domains {
		if f.domains[i].ID == id {
			return &f.domains[i], nil
		}
	}
	return nil, status.Error(codes.NotFound, "no domain")
}

func (f *fakeNVLinkDomainClient) DeleteNVLinkDomain(_ context.Context, id uuid.UUID) error {
	f.deleted = append(f.deleted, id)
	return f.err
}

type domainMemberInventory struct {
	inventorymanager.Manager
	components map[string]*component.Component
	racks      map[uuid.UUID]*rack.Rack
}

func (m domainMemberInventory) GetRacksByIDs(_ context.Context, ids []uuid.UUID, _ bool) ([]*rack.Rack, error) {
	var found []*rack.Rack
	for _, id := range ids {
		if r, ok := m.racks[id]; ok {
			found = append(found, r)
		}
	}
	return found, nil
}

func (m domainMemberInventory) GetComponentsByExternalIDs(_ context.Context, ids []string) ([]*component.Component, error) {
	var found []*component.Component
	for _, id := range ids {
		if comp, ok := m.components[id]; ok {
			found = append(found, comp)
		}
	}
	return found, nil
}

func TestFlowServerImpl_GetNVLinkDomain(t *testing.T) {
	domainID := uuid.New()
	inventory := domainMemberInventory{components: map[string]*component.Component{
		"machine-1": {
			Type:        devicetypes.ComponentTypeCompute,
			ComponentID: "machine-1",
			Status:      &types.ComponentOperationStatus{Phase: types.PhaseInUse},
		},
	}}
	core := &fakeNVLinkDomainClient{domains: []nicoapi.NVLinkDomain{{
		ID:                domainID,
		RackGroupID:       "group-01",
		Members:           []nicoapi.NVLinkDomainMember{{SlotIndex: 1, ComponentType: "Compute"}},
		ComputeMachineIDs: []string{"machine-1"},
	}}}
	for _, tc := range []struct {
		name   string
		id     string
		noCore bool
		code   codes.Code
	}{
		{name: "by UUID", id: domainID.String()},
		{name: "missing", id: uuid.NewString(), code: codes.NotFound},
		{name: "not a UUID", id: "group-01", code: codes.InvalidArgument},
		{name: "without the NICo provider", id: domainID.String(), noCore: true, code: codes.Unavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := &FlowServerImpl{inventoryManager: inventory, nvLinkDomains: core}
			if tc.noCore {
				server.nvLinkDomains = nil
			}
			got, err := server.GetNVLinkDomain(t.Context(), &pb.GetNVLinkDomainRequest{Id: tc.id})
			if tc.code != codes.OK {
				assert.Equal(t, tc.code, status.Code(err), err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, domainID.String(), got.GetDomain().GetId())
			assert.Equal(t, "group-01", got.GetDomain().GetRackGroupId())
			assert.Equal(t, pb.Phase_PHASE_IN_USE, got.GetDomain().GetOperationStatus())
			assert.Empty(t, got.GetDomain().GetComponents())
		})
	}
}

func TestFlowServerImpl_GetNVLinkDomainDerivesClusterAndTopology(t *testing.T) {
	domainID := uuid.New()
	cluster := uuid.NewString()
	rackA, rackB := uuid.New(), uuid.New()
	profileA, profileB := "GB200_NVL72R1_C2G4_WIWYNN", "GB200_NVL72R1_C2G4_SMC"
	inventory := domainMemberInventory{
		components: map[string]*component.Component{
			"machine-1": {Type: devicetypes.ComponentTypeCompute, ComponentID: "machine-1", RackID: rackA},
			"switch-1":  {Type: devicetypes.ComponentTypeNVSwitch, ComponentID: "switch-1", RackID: rackB},
		},
		racks: map[uuid.UUID]*rack.Rack{
			rackA: {RackProfileID: &profileA},
			rackB: {RackProfileID: &profileB},
		},
	}
	core := &fakeNVLinkDomainClient{
		domains: []nicoapi.NVLinkDomain{{
			ID:                domainID,
			ComputeMachineIDs: []string{"machine-1"},
			SwitchIDs:         []string{"switch-1"},
		}},
		observed: map[string]string{"switch-1": cluster},
	}
	server := &FlowServerImpl{inventoryManager: inventory, nvLinkDomains: core}

	got, err := server.GetNVLinkDomain(t.Context(), &pb.GetNVLinkDomainRequest{Id: domainID.String(), WithComponents: true})
	require.NoError(t, err)
	assert.Equal(t, cluster, got.GetDomain().GetNmxcClusterId())
	assert.Equal(t, "GB200_NVL72R1_C2G4", got.GetDomain().GetTopology())
	require.Len(t, got.GetDomain().GetComponents(), 2)
	for _, c := range got.GetDomain().GetComponents() {
		assert.Equal(t, domainID.String(), c.GetNvlDomainExternalId(), c.GetComponentId())
	}
}

func TestFlowServerImpl_GetListOfNVLinkDomains(t *testing.T) {
	named := func(id, name string) nicoapi.NVLinkDomain {
		domain := nicoapi.NVLinkDomain{ID: uuid.MustParse(id)}
		if name != "" {
			domain.Name = &name
		}
		return domain
	}
	core := &fakeNVLinkDomainClient{domains: []nicoapi.NVLinkDomain{
		named("00000000-0000-0000-0000-000000000003", "b"),
		named("00000000-0000-0000-0000-000000000002", "a"),
		named("00000000-0000-0000-0000-000000000004", ""),
		named("00000000-0000-0000-0000-000000000001", "a"),
	}}
	for _, tc := range []struct {
		name      string
		order     string
		info      *pb.StringQueryInfo
		page      *pb.Pagination
		coreErr   error
		wantCode  codes.Code
		wantIDs   []string
		wantTotal int32
	}{
		{name: "orders by name then ID", wantIDs: []string{"4", "1", "2", "3"}, wantTotal: 4},
		{name: "descending", order: "NAME_DESC", wantIDs: []string{"3", "1", "2", "4"}, wantTotal: 4},
		{name: "pages after ordering", page: &pb.Pagination{Offset: 1, Limit: 2}, wantIDs: []string{"1", "2"}, wantTotal: 4},
		{name: "offset past the end", page: &pb.Pagination{Offset: 9, Limit: 2}, wantIDs: []string{}, wantTotal: 4},
		{
			name:    "exact names",
			info:    &pb.StringQueryInfo{Patterns: []string{"a", "c"}, UseOr: true},
			wantIDs: []string{"1", "2"}, wantTotal: 2,
		},
		{
			name:    "wildcard names must all match",
			info:    &pb.StringQueryInfo{Patterns: []string{"%b%", "a"}, IsWildcard: true},
			wantIDs: []string{}, wantTotal: 0,
		},
		{name: "invalid order", order: "OTHER_ASC", wantCode: codes.InvalidArgument},
		{name: "invalid page", page: &pb.Pagination{Limit: 0}, wantCode: codes.InvalidArgument},
		{name: "Core failure", coreErr: status.Error(codes.Unavailable, "core down"), wantCode: codes.Unavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			core.err = tc.coreErr
			server := &FlowServerImpl{inventoryManager: domainMemberInventory{}, nvLinkDomains: core}
			got, err := server.GetListOfNVLinkDomains(t.Context(), &pb.GetListOfNVLinkDomainsRequest{
				Info: tc.info, Pagination: tc.page, OrderBy: tc.order,
			})
			if tc.wantCode != codes.OK {
				assert.Equal(t, tc.wantCode, status.Code(err), err)
				return
			}
			require.NoError(t, err)
			ids := make([]string, 0, len(got.GetDomains()))
			for _, domain := range got.GetDomains() {
				ids = append(ids, domain.GetId()[len(domain.GetId())-1:])
			}
			assert.Equal(t, tc.wantIDs, ids)
			assert.Equal(t, tc.wantTotal, got.GetTotal())
		})
	}
}

func TestFlowServerImpl_DeleteNVLinkDomain(t *testing.T) {
	domainID := uuid.New()
	for _, tc := range []struct {
		name    string
		id      string
		coreErr error
		code    codes.Code
		deleted []uuid.UUID
	}{
		{name: "deletes by UUID", id: domainID.String(), deleted: []uuid.UUID{domainID}},
		{name: "not a UUID", id: "group-01", code: codes.InvalidArgument},
		{
			name: "preserves Core status", id: domainID.String(),
			coreErr: status.Error(codes.FailedPrecondition, "in use"), code: codes.FailedPrecondition,
			deleted: []uuid.UUID{domainID},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			core := &fakeNVLinkDomainClient{err: tc.coreErr}
			_, err := (&FlowServerImpl{nvLinkDomains: core}).DeleteNVLinkDomain(t.Context(), &pb.DeleteNVLinkDomainRequest{Id: tc.id})
			assert.Equal(t, tc.code, status.Code(err), err)
			assert.Equal(t, tc.deleted, core.deleted)
		})
	}
}

func TestFlowServerImpl_PopulateNVLinkDomains(t *testing.T) {
	domainA := uuid.MustParse("00000000-0000-0000-0000-00000000000a")
	domainB := uuid.MustParse("00000000-0000-0000-0000-00000000000b")
	rack1, rack2 := uuid.New(), uuid.New()
	inventory := domainMemberInventory{components: map[string]*component.Component{
		"machine-1": {ComponentID: "machine-1", RackID: rack1},
		"switch-1":  {ComponentID: "switch-1", RackID: rack1},
	}}
	core := &fakeNVLinkDomainClient{domains: []nicoapi.NVLinkDomain{
		{ID: domainB, ComputeMachineIDs: []string{"machine-1"}},
		{ID: domainA, SwitchIDs: []string{"switch-1"}},
	}}
	stale := &pb.UUID{Id: uuid.NewString()}
	newRacks := func() []*pb.Rack {
		return []*pb.Rack{
			{Info: &pb.DeviceInfo{Id: protobuf.UUIDTo(rack1)}, NvlDomainIds: []*pb.UUID{stale}},
			{
				Info:       &pb.DeviceInfo{Id: protobuf.UUIDTo(rack2)},
				Components: []*pb.Component{{ComponentId: "machine-9", NvlDomainId: stale}},
			},
		}
	}
	newComponents := func() []*pb.Component {
		return []*pb.Component{{ComponentId: "machine-1", NvlDomainId: stale}, {ComponentId: "switch-1"}}
	}

	t.Run("from Core membership", func(t *testing.T) {
		server := &FlowServerImpl{inventoryManager: inventory, nvLinkDomains: core}
		racks, components := newRacks(), newComponents()
		require.NoError(t, server.populateNVLinkDomains(t.Context(), racks, components))

		assert.Equal(t, []string{domainA.String(), domainB.String()}, racks[0].GetNvlDomainExternalIds())
		assert.Equal(t, []*pb.UUID{protobuf.UUIDTo(domainA), protobuf.UUIDTo(domainB)}, racks[0].GetNvlDomainIds())
		assert.Empty(t, racks[1].GetNvlDomainIds(), "a rack without members has no Domain")
		assert.Nil(t, racks[1].GetComponents()[0].GetNvlDomainId(), "a non-member keeps no stale Domain")
		assert.Equal(t, domainB.String(), components[0].GetNvlDomainExternalId())
		assert.Equal(t, domainB.String(), components[0].GetNvlDomainId().GetId())
		assert.Equal(t, domainA.String(), components[1].GetNvlDomainExternalId())
	})
	t.Run("without the NICo provider", func(t *testing.T) {
		server := &FlowServerImpl{inventoryManager: inventory}
		racks, components := newRacks(), newComponents()
		require.NoError(t, server.populateNVLinkDomains(t.Context(), racks, components))
		assert.Empty(t, racks[0].GetNvlDomainIds())
		assert.Nil(t, components[0].GetNvlDomainId())
	})
	t.Run("Core failure", func(t *testing.T) {
		failing := &fakeNVLinkDomainClient{err: status.Error(codes.Unavailable, "core down")}
		server := &FlowServerImpl{inventoryManager: inventory, nvLinkDomains: failing}
		err := server.populateNVLinkDomains(t.Context(), newRacks(), newComponents())
		assert.Equal(t, codes.Unavailable, status.Code(err))
	})
}
