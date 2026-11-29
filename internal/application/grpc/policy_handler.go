package grpc

import (
	"context"

	"github.com/shopspring/decimal"
	pb "github.com/zeann3th/policy-service/internal/application/grpc/codegen"
	"github.com/zeann3th/policy-service/internal/core"
	"github.com/zeann3th/policy-service/internal/core/policy"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type policyHandler struct {
	pb.UnimplementedPolicyServiceServer
	service policy.Service
}

func (h *policyHandler) GetPolicyConfig(ctx context.Context, request *pb.GetPolicyConfigRequest) (*pb.GetPolicyConfigResponse, error) {
	if err := require(map[string]string{"walletType": request.WalletType, "currency": request.Currency, "tier": request.Tier, "walletId": request.WalletId}); err != nil {
		return nil, err
	}
	if err := isoCurrency(request.Currency); err != nil {
		return nil, err
	}
	response, err := h.service.GetConfig(ctx, policy.GetConfigRequest{WalletType: request.WalletType, Currency: request.Currency, Tier: request.Tier, WalletID: request.WalletId, TransactionType: request.TransactionType})
	if err != nil {
		return nil, grpcError(err)
	}
	result := &pb.GetPolicyConfigResponse{Rules: make([]*pb.PolicyRule, len(response.Rules))}
	for i, value := range response.Rules {
		details := make([]*pb.PolicyRuleDetail, len(value.Details))
		for j, detail := range value.Details {
			details[j] = &pb.PolicyRuleDetail{RangeFrom: detail.RangeFrom.String(), RangeTo: outOptionalDec(detail.RangeTo), ValueType: string(detail.ValueType), Base: detail.Base, Operator: string(detail.Operator), Value: detail.Value.String(), Cap: outOptionalDec(detail.Cap)}
		}
		result.Rules[i] = &pb.PolicyRule{PolicyType: value.PolicyType, Kind: string(value.Kind), Parameter: value.Parameter, Measure: value.Measure, TransactionType: value.TransactionType, Channel: value.Channel, Direction: string(value.Direction), WindowType: string(value.WindowType), RangeParameter: value.RangeParameter, Details: details, Source: string(value.Source)}
	}
	return result, nil
}

func (h *policyHandler) CreatePolicy(ctx context.Context, request *pb.CreatePolicyRequest) (*pb.Policy, error) {
	if err := mutation(request.UpdatedBy, request.GroupId); err != nil {
		return nil, err
	}
	fields, err := inPolicyFields(request, request.IsEnforced)
	if err != nil {
		return nil, err
	}
	groupID, _ := intID(request.GroupId)
	response, err := h.service.CreatePolicy(ctx, groupID, policy.CreatePolicyRequest{PolicyFields: fields, UpdatedBy: request.UpdatedBy})
	if err != nil {
		return nil, grpcError(err)
	}
	return outPolicy(response), nil
}

func (h *policyHandler) GetPolicy(ctx context.Context, request *pb.ScopedIdRequest) (*pb.Policy, error) {
	groupID, id, err := scopedIDs(request.ParentId, request.Id)
	if err != nil {
		return nil, err
	}
	response, err := h.service.GetPolicy(ctx, groupID, id)
	if err != nil {
		return nil, grpcError(err)
	}
	return outPolicy(response), nil
}

func (h *policyHandler) ListPolicies(ctx context.Context, request *pb.ScopedPageRequest) (*pb.PolicyPage, error) {
	groupID, err := intID(request.ParentId)
	if err != nil {
		return nil, err
	}
	pageRequest, err := page(request.Page, request.Limit)
	if err != nil {
		return nil, err
	}
	response, err := h.service.ListPolicies(ctx, groupID, pageRequest)
	if err != nil {
		return nil, grpcError(err)
	}
	result := &pb.PolicyPage{Items: make([]*pb.Policy, len(response.Items)), Page: response.Page, Limit: response.Limit, Total: response.Total}
	for i, value := range response.Items {
		result.Items[i] = outPolicy(value)
	}
	return result, nil
}

func (h *policyHandler) UpdatePolicy(ctx context.Context, request *pb.UpdatePolicyRequest) (*pb.Policy, error) {
	if err := mutation(request.UpdatedBy, request.GroupId, request.Id); err != nil {
		return nil, err
	}
	change, err := inPolicyChange(request, request.IsEnforced)
	if err != nil {
		return nil, err
	}
	groupID, _ := intID(request.GroupId)
	id, _ := intID(request.Id)
	response, err := h.service.UpdatePolicy(ctx, groupID, id, policy.UpdatePolicyRequest{PolicyChange: change, UpdatedBy: request.UpdatedBy})
	if err != nil {
		return nil, grpcError(err)
	}
	return outPolicy(response), nil
}

func (h *policyHandler) DeletePolicy(ctx context.Context, request *pb.DeleteScopedRequest) (*pb.DeleteResponse, error) {
	if err := mutation(request.UpdatedBy, request.ParentId, request.Id); err != nil {
		return nil, err
	}
	groupID, _ := intID(request.ParentId)
	id, _ := intID(request.Id)
	if err := h.service.DeletePolicy(ctx, groupID, id, core.ActorRequest{UpdatedBy: request.UpdatedBy}); err != nil {
		return nil, grpcError(err)
	}
	return &pb.DeleteResponse{}, nil
}

func (h *policyHandler) CreateCustomPolicy(ctx context.Context, request *pb.CreateCustomPolicyRequest) (*pb.CustomPolicy, error) {
	if err := require(map[string]string{"walletId": request.WalletId}); err != nil {
		return nil, err
	}
	if err := mutation(request.UpdatedBy); err != nil {
		return nil, err
	}
	fields, err := inPolicyFields(request, request.IsEnforced)
	if err != nil {
		return nil, err
	}
	response, err := h.service.CreateCustomPolicy(ctx, request.WalletId, policy.CreateCustomPolicyRequest{PolicyFields: fields, Reason: request.Reason, UpdatedBy: request.UpdatedBy})
	if err != nil {
		return nil, grpcError(err)
	}
	return outCustomPolicy(response), nil
}

func (h *policyHandler) GetCustomPolicy(ctx context.Context, request *pb.WalletIdRequest) (*pb.CustomPolicy, error) {
	if err := require(map[string]string{"walletId": request.WalletId}); err != nil {
		return nil, err
	}
	id, err := intID(request.Id)
	if err != nil {
		return nil, err
	}
	response, err := h.service.GetCustomPolicy(ctx, request.WalletId, id)
	if err != nil {
		return nil, grpcError(err)
	}
	return outCustomPolicy(response), nil
}

func (h *policyHandler) ListCustomPolicies(ctx context.Context, request *pb.WalletPageRequest) (*pb.CustomPolicyPage, error) {
	if err := require(map[string]string{"walletId": request.WalletId}); err != nil {
		return nil, err
	}
	pageRequest, err := page(request.Page, request.Limit)
	if err != nil {
		return nil, err
	}
	response, err := h.service.ListCustomPolicies(ctx, request.WalletId, pageRequest)
	if err != nil {
		return nil, grpcError(err)
	}
	result := &pb.CustomPolicyPage{Items: make([]*pb.CustomPolicy, len(response.Items)), Page: response.Page, Limit: response.Limit, Total: response.Total}
	for i, value := range response.Items {
		result.Items[i] = outCustomPolicy(value)
	}
	return result, nil
}

func (h *policyHandler) UpdateCustomPolicy(ctx context.Context, request *pb.UpdateCustomPolicyRequest) (*pb.CustomPolicy, error) {
	if err := require(map[string]string{"walletId": request.WalletId}); err != nil {
		return nil, err
	}
	if err := mutation(request.UpdatedBy, request.Id); err != nil {
		return nil, err
	}
	change, err := inPolicyChange(request, request.IsEnforced)
	if err != nil {
		return nil, err
	}
	id, _ := intID(request.Id)
	response, err := h.service.UpdateCustomPolicy(ctx, request.WalletId, id, policy.UpdateCustomPolicyRequest{PolicyChange: change, Reason: request.Reason, UpdatedBy: request.UpdatedBy})
	if err != nil {
		return nil, grpcError(err)
	}
	return outCustomPolicy(response), nil
}

func (h *policyHandler) DeleteCustomPolicy(ctx context.Context, request *pb.DeleteCustomPolicyRequest) (*pb.DeleteResponse, error) {
	if err := require(map[string]string{"walletId": request.WalletId}); err != nil {
		return nil, err
	}
	if err := mutation(request.UpdatedBy, request.Id); err != nil {
		return nil, err
	}
	id, _ := intID(request.Id)
	if err := h.service.DeleteCustomPolicy(ctx, request.WalletId, id, core.ActorRequest{UpdatedBy: request.UpdatedBy}); err != nil {
		return nil, grpcError(err)
	}
	return &pb.DeleteResponse{}, nil
}

func scopedIDs(parent, id uint64) (int64, int64, error) {
	parentID, err := intID(parent)
	if err != nil {
		return 0, 0, err
	}
	itemID, err := intID(id)
	return parentID, itemID, err
}

// policyChangeMessage is what every proto request that changes a policy
// carries (system or custom, create or update).
type policyChangeMessage interface {
	GetRangeParameterId() uint64
	GetDetails() []*pb.PolicyDetail
	GetEffectiveFrom() *timestamppb.Timestamp
	GetEffectiveTo() *timestamppb.Timestamp
}

// policyFieldsMessage is what a proto request creating a policy carries.
type policyFieldsMessage interface {
	policyChangeMessage
	GetPolicyTypeId() uint64
	GetTransactionType() string
	GetChannel() string
	GetDirection() string
	GetWindowType() string
	GetMeasureParameterId() uint64
}

// inPolicyChange parses a change; isEnforced is passed apart because an
// interface cannot see whether an optional proto bool was set.
func inPolicyChange(message policyChangeMessage, isEnforced *bool) (policy.PolicyChange, error) {
	rangeID, err := optionalID(message.GetRangeParameterId())
	if err != nil {
		return policy.PolicyChange{}, err
	}
	details := make([]policy.DetailRequest, len(message.GetDetails()))
	for i, value := range message.GetDetails() {
		detail, err := inDetail(value)
		if err != nil {
			return policy.PolicyChange{}, err
		}
		details[i] = detail
	}
	from, err := ts(message.GetEffectiveFrom())
	if err != nil {
		return policy.PolicyChange{}, err
	}
	to, err := ts(message.GetEffectiveTo())
	if err != nil {
		return policy.PolicyChange{}, err
	}
	return policy.PolicyChange{IsEnforced: isEnforced, RangeParameterID: rangeID, Details: details, EffectiveFrom: from, EffectiveTo: to}, nil
}

func inDetail(message *pb.PolicyDetail) (policy.DetailRequest, error) {
	if err := firstError(
		enum[policy.ValueType]("valueType", message.GetValueType()),
		enum[policy.Operator]("operator", message.GetOperator()),
	); err != nil {
		return policy.DetailRequest{}, err
	}
	value, err := dec(message.GetValue())
	if err != nil {
		return policy.DetailRequest{}, err
	}
	from := decimal.Zero
	if message.GetRangeFrom() != "" {
		if from, err = dec(message.GetRangeFrom()); err != nil {
			return policy.DetailRequest{}, err
		}
	}
	to, err := optionalDec(message.RangeTo)
	if err != nil {
		return policy.DetailRequest{}, err
	}
	capValue, err := optionalDec(message.Cap)
	if err != nil {
		return policy.DetailRequest{}, err
	}
	baseID, err := optionalID(message.GetBaseParameterId())
	if err != nil {
		return policy.DetailRequest{}, err
	}
	return policy.DetailRequest{RangeFrom: from, RangeTo: to, ValueType: policy.ValueType(message.GetValueType()), BaseParameterID: baseID, Operator: policy.Operator(message.GetOperator()), Value: &value, Cap: capValue}, nil
}

func inPolicyFields(message policyFieldsMessage, isEnforced *bool) (policy.PolicyFields, error) {
	if err := firstError(
		enum[policy.Direction]("direction", message.GetDirection()),
		enum[policy.WindowType]("windowType", message.GetWindowType()),
	); err != nil {
		return policy.PolicyFields{}, err
	}
	typeID, err := intID(message.GetPolicyTypeId())
	if err != nil {
		return policy.PolicyFields{}, err
	}
	measureID, err := optionalID(message.GetMeasureParameterId())
	if err != nil {
		return policy.PolicyFields{}, err
	}
	change, err := inPolicyChange(message, isEnforced)
	if err != nil {
		return policy.PolicyFields{}, err
	}
	return policy.PolicyFields{
		PolicyTypeID:       typeID,
		TransactionType:    message.GetTransactionType(),
		Channel:            message.GetChannel(),
		Direction:          policy.Direction(message.GetDirection()),
		WindowType:         policy.WindowType(message.GetWindowType()),
		MeasureParameterID: measureID,
		PolicyChange:       change,
	}, nil
}
