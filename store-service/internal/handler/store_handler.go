package handler

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/1tsndre/mini-go-project/pkg/logger"
	"github.com/1tsndre/mini-go-project/pkg/response"
	"github.com/1tsndre/mini-go-project/pkg/upload"
	"github.com/1tsndre/mini-go-project/store-service/internal/constant"
	"github.com/1tsndre/mini-go-project/store-service/internal/dto"
	"github.com/1tsndre/mini-go-project/store-service/internal/middleware"
	"github.com/1tsndre/mini-go-project/store-service/internal/service"
	"github.com/google/uuid"
)

type StoreHandler struct {
	service  service.StoreService
	uploader *upload.Uploader
}

func NewStoreHandler(service service.StoreService, uploader *upload.Uploader) *StoreHandler {
	return &StoreHandler{service: service, uploader: uploader}
}

func (h *StoreHandler) CreateStore(w http.ResponseWriter, r *http.Request) {
	var (
		req  dto.StoreRequest
		errs []response.Error
	)

	userID, err := uuid.Parse(middleware.GetUserID(r.Context()))
	if err != nil {
		response.Failure(w, http.StatusUnauthorized, middleware.BuildMeta(r), response.Error{Code: constant.ErrCodeUnauthorized, Message: constant.MsgInvalidUser})
		return
	}

	if !decodeBody(w, r, &req) {
		return
	}

	switch {
	case req.Name == "":
		errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "name", Message: constant.MsgIsRequired})
	case len(req.Name) > constant.MaxVarcharLength:
		errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "name", Message: fmt.Sprintf(constant.MsgMaxCharacters, constant.MaxVarcharLength)})
	}

	if len(req.Description) > constant.MaxDescriptionLength {
		errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "description", Message: fmt.Sprintf(constant.MsgMaxCharacters, constant.MaxDescriptionLength)})
	}

	if len(errs) > 0 {
		response.Failure(w, http.StatusBadRequest, middleware.BuildMeta(r), errs...)
		return
	}

	store, err := h.service.CreateStore(r.Context(), userID, req)
	if err != nil {
		serviceFailure(w, r, err)
		return
	}
	response.Success(w, http.StatusCreated, store, middleware.BuildMeta(r))
}

func (h *StoreHandler) GetStore(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		response.Failure(w, http.StatusBadRequest, middleware.BuildMeta(r), response.Error{Code: constant.ErrCodeValidation, Message: fmt.Sprintf(constant.MsgInvalidID, "store")})
		return
	}

	store, err := h.service.GetStoreByID(r.Context(), id)
	if err != nil {
		serviceFailure(w, r, err)
		return
	}
	response.Success(w, http.StatusOK, store, middleware.BuildMeta(r))
}

func (h *StoreHandler) GetMyStore(w http.ResponseWriter, r *http.Request) {
	userID, err := uuid.Parse(middleware.GetUserID(r.Context()))
	if err != nil {
		response.Failure(w, http.StatusUnauthorized, middleware.BuildMeta(r), response.Error{Code: constant.ErrCodeUnauthorized, Message: constant.MsgInvalidUser})
		return
	}

	store, err := h.service.GetStoreByUserID(r.Context(), userID)
	if err != nil {
		serviceFailure(w, r, err)
		return
	}
	response.Success(w, http.StatusOK, store, middleware.BuildMeta(r))
}

func (h *StoreHandler) UpdateStore(w http.ResponseWriter, r *http.Request) {
	var (
		req  dto.StoreRequest
		errs []response.Error
	)

	userID, err := uuid.Parse(middleware.GetUserID(r.Context()))
	if err != nil {
		response.Failure(w, http.StatusUnauthorized, middleware.BuildMeta(r), response.Error{Code: constant.ErrCodeUnauthorized, Message: constant.MsgInvalidUser})
		return
	}

	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		response.Failure(w, http.StatusBadRequest, middleware.BuildMeta(r), response.Error{Code: constant.ErrCodeValidation, Message: fmt.Sprintf(constant.MsgInvalidID, "store")})
		return
	}

	if !decodeBody(w, r, &req) {
		return
	}

	if len(req.Name) > constant.MaxVarcharLength {
		errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "name", Message: fmt.Sprintf(constant.MsgMaxCharacters, constant.MaxVarcharLength)})
	}
	if len(req.Description) > constant.MaxDescriptionLength {
		errs = append(errs, response.Error{Code: constant.ErrCodeValidation, Field: "description", Message: fmt.Sprintf(constant.MsgMaxCharacters, constant.MaxDescriptionLength)})
	}

	if len(errs) > 0 {
		response.Failure(w, http.StatusBadRequest, middleware.BuildMeta(r), errs...)
		return
	}

	store, err := h.service.UpdateStore(r.Context(), userID, id, req)
	if err != nil {
		serviceFailure(w, r, err)
		return
	}
	response.Success(w, http.StatusOK, store, middleware.BuildMeta(r))
}

func (h *StoreHandler) UploadLogo(w http.ResponseWriter, r *http.Request) {
	var maxErr *http.MaxBytesError

	userID, err := uuid.Parse(middleware.GetUserID(r.Context()))
	if err != nil {
		response.Failure(w, http.StatusUnauthorized, middleware.BuildMeta(r), response.Error{Code: constant.ErrCodeUnauthorized, Message: constant.MsgInvalidUser})
		return
	}

	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		response.Failure(w, http.StatusBadRequest, middleware.BuildMeta(r), response.Error{Code: constant.ErrCodeValidation, Message: fmt.Sprintf(constant.MsgInvalidID, "store")})
		return
	}

	file, header, err := r.FormFile("logo")
	if err != nil {
		if errors.As(err, &maxErr) {
			response.Failure(w, http.StatusRequestEntityTooLarge, middleware.BuildMeta(r), response.Error{Code: constant.ErrCodeValidation, Message: constant.MsgRequestBodyTooLarge})
		} else {
			response.Failure(w, http.StatusBadRequest, middleware.BuildMeta(r), response.Error{Code: constant.ErrCodeValidation, Message: fmt.Sprintf(constant.MsgFileRequired, "logo")})
		}
		return
	}
	defer file.Close()

	newLogoURL, err := h.uploader.Upload(file, header, constant.UploadDirStores)
	if errors.Is(err, upload.ErrInvalidFile) {
		response.Failure(w, http.StatusBadRequest, middleware.BuildMeta(r), response.Error{Code: constant.ErrCodeValidation, Message: err.Error()})
		return
	}
	if err != nil {
		logger.Error(r.Context(), constant.LogUploadSaveFailed, err)
		response.Failure(w, http.StatusInternalServerError, middleware.BuildMeta(r), response.Error{Code: constant.ErrCodeInternal, Message: constant.MsgInternalServerError})
		return
	}

	store, oldLogoURL, err := h.service.UpdateLogo(r.Context(), userID, id, newLogoURL)
	if err != nil {
		h.uploader.Delete(newLogoURL)
		serviceFailure(w, r, err)
		return
	}
	h.uploader.Delete(oldLogoURL)
	response.Success(w, http.StatusOK, store, middleware.BuildMeta(r))
}
