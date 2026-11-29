package grpc

import (
	"context"

	pb "github.com/zeann3th/policy-service/internal/application/grpc/codegen"
	"github.com/zeann3th/policy-service/internal/core"
	"github.com/zeann3th/policy-service/internal/core/parameter"
)

type parameterHandler struct {
	pb.UnimplementedParameterServiceServer
	service parameter.Service
}

func (h *parameterHandler) CreateParameter(ctx context.Context, request *pb.CreateParameterRequest) (*pb.Parameter, error) {
	if err := require(map[string]string{"code": request.Code, "source": request.Source, "updatedBy": request.UpdatedBy}); err != nil {
		return nil, err
	}
	response, err := h.service.Create(ctx, parameter.CreateRequest{Code: request.Code, Description: request.Description, Source: parameter.Source(request.Source), Expression: request.Expression, Reported: request.Reported, Active: request.Active, UpdatedBy: request.UpdatedBy})
	if err != nil {
		return nil, grpcError(err)
	}
	return outParameter(response), nil
}

func (h *parameterHandler) GetParameter(ctx context.Context, request *pb.IdRequest) (*pb.Parameter, error) {
	id, err := intID(request.Id)
	if err != nil {
		return nil, err
	}
	response, err := h.service.Get(ctx, id)
	if err != nil {
		return nil, grpcError(err)
	}
	return outParameter(response), nil
}

func (h *parameterHandler) ListParameters(ctx context.Context, request *pb.PageRequest) (*pb.ParameterPage, error) {
	pageRequest, err := page(request.Page, request.Limit)
	if err != nil {
		return nil, err
	}
	response, err := h.service.List(ctx, pageRequest)
	if err != nil {
		return nil, grpcError(err)
	}
	result := &pb.ParameterPage{Items: make([]*pb.Parameter, len(response.Items)), Page: response.Page, Limit: response.Limit, Total: response.Total}
	for i, value := range response.Items {
		result.Items[i] = outParameter(value)
	}
	return result, nil
}

func (h *parameterHandler) UpdateParameter(ctx context.Context, request *pb.UpdateParameterRequest) (*pb.Parameter, error) {
	if err := mutation(request.UpdatedBy, request.Id); err != nil {
		return nil, err
	}
	if request.Active == nil || request.Reported == nil {
		return nil, grpcError(core.ErrBadRequest.WithMessage("active and reported are required"))
	}
	id, err := intID(request.Id)
	if err != nil {
		return nil, err
	}
	response, err := h.service.Update(ctx, id, parameter.UpdateRequest{Description: request.Description, Expression: request.Expression, Reported: request.Reported, Active: request.Active, UpdatedBy: request.UpdatedBy})
	if err != nil {
		return nil, grpcError(err)
	}
	return outParameter(response), nil
}

func (h *parameterHandler) DeleteParameter(ctx context.Context, request *pb.DeleteByIdRequest) (*pb.DeleteResponse, error) {
	if err := mutation(request.UpdatedBy, request.Id); err != nil {
		return nil, err
	}
	id, err := intID(request.Id)
	if err != nil {
		return nil, err
	}
	if err := h.service.Delete(ctx, id, core.ActorRequest{UpdatedBy: request.UpdatedBy}); err != nil {
		return nil, grpcError(err)
	}
	return &pb.DeleteResponse{}, nil
}
