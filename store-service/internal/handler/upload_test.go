package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/1tsndre/mini-go-project/pkg/upload"
	"github.com/1tsndre/mini-go-project/store-service/internal/middleware"
	"github.com/1tsndre/mini-go-project/store-service/internal/model"
	"github.com/1tsndre/mini-go-project/store-service/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

func multipartRequest(t *testing.T, field string, size int) *http.Request {
	t.Helper()
	var (
		body bytes.Buffer
		mw   = multipart.NewWriter(&body)
	)

	part, err := mw.CreateFormFile(field, "photo.png")
	assert.NoError(t, err)
	_, err = part.Write(bytes.Repeat([]byte("a"), size))
	assert.NoError(t, err)
	assert.NoError(t, mw.Close())

	req := httptest.NewRequest(http.MethodPost, "/upload", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

type uploadImageService struct {
	service.ProductService
}

func (uploadImageService) UpdateImage(_ context.Context, _, _ uuid.UUID, imageURL string) (*model.Product, string, error) {
	return &model.Product{ImageURL: imageURL}, "", nil
}

func TestUploadImage(t *testing.T) {
	const limit = 1 << 20

	tests := []struct {
		name     string
		req      *http.Request
		wantCode int
	}{
		{name: "saved", req: multipartRequest(t, "image", 1<<10), wantCode: http.StatusOK},
		{name: "over the body limit", req: multipartRequest(t, "image", 2<<20), wantCode: http.StatusRequestEntityTooLarge},
		{name: "no file", req: httptest.NewRequest(http.MethodPost, "/upload", nil), wantCode: http.StatusBadRequest},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var (
				dir     = t.TempDir()
				rec     = httptest.NewRecorder()
				req     = tt.req.WithContext(context.WithValue(tt.req.Context(), middleware.ContextUserID, uuid.NewString()))
				handler = NewProductHandler(uploadImageService{}, upload.NewUploader(dir, limit))
				body    struct {
					Data struct {
						ImageURL string `json:"image_url"`
					} `json:"data"`
				}
			)

			req.SetPathValue("id", uuid.NewString())
			middleware.MaxBodyBytes(limit)(http.HandlerFunc(handler.UploadImage)).ServeHTTP(rec, req)

			assert.Equal(t, tt.wantCode, rec.Code)
			if tt.wantCode == http.StatusOK {
				assert.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
				assert.FileExists(t, filepath.Join(dir, body.Data.ImageURL))
			}
		})
	}
}
