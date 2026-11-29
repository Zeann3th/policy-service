package http

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/zeann3th/policy-service/internal/core"
	"github.com/zeann3th/policy-service/internal/core/parameter"
)

type parameterHandler struct {
	service parameter.Service
}

func RegisterParameterRoutes(routes *gin.RouterGroup, service parameter.Service) {
	handler := &parameterHandler{service: service}
	routes.POST("/v1/parameters", handler.create)
	routes.GET("/v1/parameters", handler.list)
	routes.GET("/v1/parameters/:parameterId", handler.get)
	routes.PUT("/v1/parameters/:parameterId", handler.update)
	routes.DELETE("/v1/parameters/:parameterId", handler.delete)
}

// create godoc
//
//	@Summary	Create a parameter
//	@Tags		Parameters
//	@Accept		json
//	@Produce	json
//	@Param		request		body		parameter.CreateRequest	true	"Parameter"
//	@Success	201			{object}	parameter.Response
//	@Failure	400,409,500	{object}	core.AppError
//	@Router		/v1/parameters [post]
func (h *parameterHandler) create(c *gin.Context) {
	var request parameter.CreateRequest
	if !bindJSON(c, &request) {
		return
	}
	response, err := h.service.Create(c.Request.Context(), request)
	if err != nil {
		handleError(c, err)
		return
	}
	c.JSON(http.StatusCreated, response)
}

// get godoc
//
//	@Summary	Get a parameter
//	@Tags		Parameters
//	@Produce	json
//	@Param		parameterId		path		integer	true	"Parameter ID"	minimum(1)
//	@Success	200			{object}	parameter.Response
//	@Failure	400,404,500	{object}	core.AppError
//	@Router		/v1/parameters/{parameterId} [get]
func (h *parameterHandler) get(c *gin.Context) {
	id, ok := pathID(c, "parameterId")
	if !ok {
		return
	}
	response, err := h.service.Get(c.Request.Context(), id)
	if err != nil {
		handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, response)
}

// list godoc
//
//	@Summary	List parameters
//	@Tags		Parameters
//	@Produce	json
//	@Param		page	query		integer	false	"Page number"	default(1)	minimum(1)
//	@Param		limit	query		integer	false	"Page size"		default(20)	minimum(1)	maximum(100)
//	@Success	200		{object}	parameterPageResponse
//	@Failure	400,500	{object}	core.AppError
//	@Router		/v1/parameters [get]
func (h *parameterHandler) list(c *gin.Context) {
	page, ok := bindPage(c)
	if !ok {
		return
	}
	response, err := h.service.List(c.Request.Context(), page)
	if err != nil {
		handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, response)
}

// update godoc
//
//	@Summary		Update a parameter
//	@Description	The code and source are immutable; a new expression is checked like on create.
//	@Tags			Parameters
//	@Accept			json
//	@Produce		json
//	@Param			parameterId			path		integer				true	"Parameter ID"	minimum(1)
//	@Param			request			body		parameter.UpdateRequest	true	"Mutable parameter fields"
//	@Success		200				{object}	parameter.Response
//	@Failure		400,404,409,500	{object}	core.AppError
//	@Router			/v1/parameters/{parameterId} [put]
func (h *parameterHandler) update(c *gin.Context) {
	id, ok := pathID(c, "parameterId")
	if !ok {
		return
	}
	var request parameter.UpdateRequest
	if !bindJSON(c, &request) {
		return
	}
	response, err := h.service.Update(c.Request.Context(), id, request)
	if err != nil {
		handleError(c, err)
		return
	}
	c.JSON(http.StatusOK, response)
}

// delete godoc
//
//	@Summary	Delete a parameter
//	@Tags		Parameters
//	@Accept		json
//	@Param		parameterId	path	integer				true	"Parameter ID"	minimum(1)
//	@Param		request	body	core.ActorRequest	true	"Audit actor"
//	@Success	204
//	@Failure	400,404,409,500	{object}	core.AppError
//	@Router		/v1/parameters/{parameterId} [delete]
func (h *parameterHandler) delete(c *gin.Context) {
	id, ok := pathID(c, "parameterId")
	if !ok {
		return
	}
	var request core.ActorRequest
	if !bindJSON(c, &request) {
		return
	}
	if err := h.service.Delete(c.Request.Context(), id, request); err != nil {
		handleError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
