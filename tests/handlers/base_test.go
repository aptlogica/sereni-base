package handlers_test

import (
	"bytes"
	"context"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aptlogica/sereni-base/internal/dto"
	"github.com/aptlogica/sereni-base/internal/handlers"
	"github.com/aptlogica/sereni-base/internal/middleware"
	"github.com/aptlogica/sereni-base/internal/models/tenant"
	"github.com/aptlogica/sereni-base/tests/handlers/mocks"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
)

const testBaseID = "11111111-1111-1111-1111-111111111111"

func TestNewBaseHandler(t *testing.T) {
	handler := handlers.NewBaseHandler(nil)
	assert.NotNil(t, handler)
}

func TestBaseHandler_CreateBase_MissingTitle(t *testing.T) {
	handler := handlers.NewBaseHandler(nil)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/base", nil)
	c.Request.Header.Set("Content-Type", "multipart/form-data")
	c.Set("schema", "test_schema")
	c.Set("user_id", "user123")

	handler.CreateBase(c)

	assert.NotEqual(t, 200, w.Code)
}

func TestBaseHandler_CreateBase_Success(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockService := mocks.NewMockBaseManagementService(ctrl)
	mockService.EXPECT().CreateBaseWithImage(gomock.Any(), gomock.Any(), "test", "user123", gomock.Any()).Return(tenant.Base{}, nil)
	handler := handlers.NewBaseHandler(mockService)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	_ = writer.WriteField("title", "Base")
	_ = writer.WriteField("workspace_id", "w1")
	_ = writer.WriteField("description", "desc")
	_ = writer.Close()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/bases", body)
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	c.Set("schema", "test")
	c.Set("user_id", "user123")

	handler.CreateBase(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestBaseHandler_CreateBase_TitleTooLong(t *testing.T) {
	handler := handlers.NewBaseHandler(nil)

	longTitle := string(bytes.Repeat([]byte("a"), 260))
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	_ = writer.WriteField("title", longTitle)
	_ = writer.WriteField("workspace_id", "w1")
	_ = writer.Close()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/bases", body)
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())

	handler.CreateBase(c)
	assert.NotEqual(t, http.StatusOK, w.Code)
}

func TestBaseHandler_GetBaseByID_Success(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockService := mocks.NewMockBaseManagementService(ctrl)
	mockService.EXPECT().GetBaseByID(gomock.Any(), "test", testBaseID).Return(tenant.Base{}, nil)
	handler := handlers.NewBaseHandler(mockService)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/bases/"+testBaseID, nil)
	c.Params = gin.Params{{Key: "id", Value: testBaseID}}
	c.Set("schema", "test")

	handler.GetBaseByID(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestBaseHandler_GetBaseByID_ServiceError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockService := mocks.NewMockBaseManagementService(ctrl)
	mockService.EXPECT().GetBaseByID(gomock.Any(), "test", testBaseID).Return(tenant.Base{}, errors.New("not found"))
	handler := handlers.NewBaseHandler(mockService)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/bases/"+testBaseID, nil)
	c.Params = gin.Params{{Key: "id", Value: testBaseID}}
	c.Set("schema", "test")

	handler.GetBaseByID(c)
	assert.NotEqual(t, http.StatusOK, w.Code)
}

func TestBaseHandler_GetBaseByID_InvalidID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := handlers.NewBaseHandler(nil)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/bases/invalid", nil)
	c.Params = gin.Params{{Key: "id", Value: "invalid"}}

	handler.GetBaseByID(c)
	assert.NotEqual(t, http.StatusOK, w.Code)
}

func TestBaseHandler_GetBaseByID_MissingID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := handlers.NewBaseHandler(nil)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/bases/", nil)
	c.Params = gin.Params{{Key: "id", Value: ""}}

	handler.GetBaseByID(c)
	assert.NotEqual(t, http.StatusOK, w.Code)
}

func TestBaseHandler_UpdateBase_Success(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockService := mocks.NewMockBaseManagementService(ctrl)
	mockService.EXPECT().GetBaseByID(gomock.Any(), "test", testBaseID).Return(tenant.Base{}, nil)
	mockService.EXPECT().UpdateBase(gomock.Any(), "test", testBaseID, gomock.Any(), "user123", gomock.Any(), gomock.Any()).Return(tenant.Base{}, nil)
	handler := handlers.NewBaseHandler(mockService)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	body := strings.NewReader("title=New+Title&description=desc")
	c.Request = httptest.NewRequest("PUT", "/bases/"+testBaseID, body)
	c.Request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	c.Params = gin.Params{{Key: "id", Value: testBaseID}}
	c.Set("schema", "test")
	c.Set("user_id", "user123")

	handler.UpdateBase(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestBaseHandler_UpdateBase_TitleTooLong(t *testing.T) {
	handler := handlers.NewBaseHandler(nil)

	longTitle := string(bytes.Repeat([]byte("a"), 260))
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	_ = writer.WriteField("title", longTitle)
	_ = writer.Close()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("PUT", "/bases/"+testBaseID, body)
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	c.Params = gin.Params{{Key: "id", Value: testBaseID}}

	handler.UpdateBase(c)
	assert.NotEqual(t, http.StatusOK, w.Code)
}

func TestBaseHandler_UpdateBase_WithImage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockService := mocks.NewMockBaseManagementService(ctrl)
	mockService.EXPECT().GetBaseByID(gomock.Any(), "test", testBaseID).Return(tenant.Base{}, nil)
	mockService.EXPECT().UpdateBase(gomock.Any(), "test", testBaseID, gomock.Any(), "user123", gomock.Any(), gomock.Any()).Return(tenant.Base{}, nil)
	handler := handlers.NewBaseHandler(mockService)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	_ = writer.WriteField("title", "New Title")
	part, _ := writer.CreateFormFile("image", "img.png")
	_, _ = part.Write([]byte("fake"))
	_ = writer.Close()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("PUT", "/bases/"+testBaseID, body)
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	c.Params = gin.Params{{Key: "id", Value: testBaseID}}
	c.Set("schema", "test")
	c.Set("user_id", "user123")

	handler.UpdateBase(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestBaseHandler_UpdateBase_RemoveImage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockService := mocks.NewMockBaseManagementService(ctrl)
	mockService.EXPECT().GetBaseByID(gomock.Any(), "test", testBaseID).Return(tenant.Base{}, nil)
	mockService.EXPECT().UpdateBase(gomock.Any(), "test", testBaseID, gomock.Any(), "user123", gomock.Any(), gomock.Any()).Return(tenant.Base{}, nil)
	handler := handlers.NewBaseHandler(mockService)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	_ = writer.WriteField("title", "New Title")
	_ = writer.WriteField("remove_image", "true")
	_ = writer.Close()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("PUT", "/bases/"+testBaseID, body)
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	c.Params = gin.Params{{Key: "id", Value: testBaseID}}
	c.Set("schema", "test")
	c.Set("user_id", "user123")

	handler.UpdateBase(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestBaseHandler_UpdateBase_ServiceError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockService := mocks.NewMockBaseManagementService(ctrl)
	mockService.EXPECT().GetBaseByID(gomock.Any(), "test", testBaseID).Return(tenant.Base{}, nil)
	mockService.EXPECT().UpdateBase(gomock.Any(), "test", testBaseID, gomock.Any(), "user123", gomock.Any(), gomock.Any()).Return(tenant.Base{}, errors.New("update failed"))
	handler := handlers.NewBaseHandler(mockService)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	_ = writer.WriteField("title", "New Title")
	_ = writer.Close()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("PUT", "/bases/"+testBaseID, body)
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	c.Params = gin.Params{{Key: "id", Value: testBaseID}}
	c.Set("schema", "test")
	c.Set("user_id", "user123")

	handler.UpdateBase(c)
	assert.NotEqual(t, http.StatusOK, w.Code)
}

func TestBaseHandler_UpdateBase_AddImageError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockService := mocks.NewMockBaseManagementService(ctrl)
	mockService.EXPECT().GetBaseByID(gomock.Any(), "test", testBaseID).Return(tenant.Base{}, nil)
	mockService.EXPECT().UpdateBase(gomock.Any(), "test", testBaseID, gomock.Any(), "user123", gomock.Any(), gomock.Any()).Return(tenant.Base{}, errors.New("add image failed"))
	handler := handlers.NewBaseHandler(mockService)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	_ = writer.WriteField("title", "New Title")
	part, _ := writer.CreateFormFile("image", "img.png")
	_, _ = part.Write([]byte("fake"))
	_ = writer.Close()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("PUT", "/bases/"+testBaseID, body)
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	c.Params = gin.Params{{Key: "id", Value: testBaseID}}
	c.Set("schema", "test")
	c.Set("user_id", "user123")

	handler.UpdateBase(c)
	assert.NotEqual(t, http.StatusOK, w.Code)
}

func TestBaseHandler_UpdateBase_RemoveImageError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockService := mocks.NewMockBaseManagementService(ctrl)
	mockService.EXPECT().GetBaseByID(gomock.Any(), "test", testBaseID).Return(tenant.Base{}, nil)
	mockService.EXPECT().UpdateBase(gomock.Any(), "test", testBaseID, gomock.Any(), "user123", gomock.Any(), gomock.Any()).Return(tenant.Base{}, errors.New("remove image failed"))
	handler := handlers.NewBaseHandler(mockService)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	_ = writer.WriteField("title", "New Title")
	_ = writer.WriteField("remove_image", "true")
	_ = writer.Close()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("PUT", "/bases/"+testBaseID, body)
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	c.Params = gin.Params{{Key: "id", Value: testBaseID}}
	c.Set("schema", "test")
	c.Set("user_id", "user123")

	handler.UpdateBase(c)
	assert.NotEqual(t, http.StatusOK, w.Code)
}

func TestBaseHandler_DeleteBase_Success(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockService := mocks.NewMockBaseManagementService(ctrl)
	mockService.EXPECT().DeleteBase(gomock.Any(), "test", testBaseID).Return(nil)
	handler := handlers.NewBaseHandler(mockService)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("DELETE", "/bases/"+testBaseID, nil)
	c.Params = gin.Params{{Key: "id", Value: testBaseID}}
	c.Set("schema", "test")

	handler.DeleteBase(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestBaseHandler_DeleteBase_ServiceError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockService := mocks.NewMockBaseManagementService(ctrl)
	mockService.EXPECT().DeleteBase(gomock.Any(), "test", testBaseID).Return(errors.New("delete failed"))
	handler := handlers.NewBaseHandler(mockService)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("DELETE", "/bases/"+testBaseID, nil)
	c.Params = gin.Params{{Key: "id", Value: testBaseID}}
	c.Set("schema", "test")

	handler.DeleteBase(c)
	assert.NotEqual(t, http.StatusOK, w.Code)
}

func TestBaseHandler_GetTablesByBaseId_Success(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockService := mocks.NewMockBaseManagementService(ctrl)
	mockService.EXPECT().GetBaseByID(gomock.Any(), "test", testBaseID).Return(tenant.Base{}, nil)
	mockService.EXPECT().GetTablesByBaseId(gomock.Any(), "test", testBaseID).Return([]dto.TableResponse{}, nil)
	handler := handlers.NewBaseHandler(mockService)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/bases/"+testBaseID+"/tables", nil)
	c.Params = gin.Params{{Key: "id", Value: testBaseID}}
	c.Set("schema", "test")

	handler.GetTablesByBaseId(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestBaseHandler_GetTablesByBaseId_LeavesOutHiddenTables(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()
	mockService := mocks.NewMockBaseManagementService(ctrl)
	seen, hidden := uuid.New(), uuid.New()
	mockService.EXPECT().GetBaseByID(gomock.Any(), "test", testBaseID).Return(tenant.Base{}, nil)
	mockService.EXPECT().GetTablesByBaseId(gomock.Any(), "test", testBaseID).
		Return([]dto.TableResponse{{Model: dto.ModelResponse{ID: seen}}, {Model: dto.ModelResponse{ID: hidden}}}, nil)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/base/"+testBaseID+"/tables", nil)
	c.Params = gin.Params{{Key: "id", Value: testBaseID}}
	c.Set("schema", "test")
	c.Set(middleware.ModelAccessFilterKey, func(id string) bool { return id == seen.String() })
	handlers.NewBaseHandler(mockService).GetTablesByBaseId(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), seen.String())
	assert.NotContains(t, w.Body.String(), hidden.String())
}

func TestBaseHandler_GetTablesByBaseId_ServiceError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockService := mocks.NewMockBaseManagementService(ctrl)
	mockService.EXPECT().GetBaseByID(gomock.Any(), "test", testBaseID).Return(tenant.Base{}, nil)
	mockService.EXPECT().GetTablesByBaseId(gomock.Any(), "test", testBaseID).Return(nil, errors.New("fetch failed"))
	handler := handlers.NewBaseHandler(mockService)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/bases/"+testBaseID+"/tables", nil)
	c.Params = gin.Params{{Key: "id", Value: testBaseID}}
	c.Set("schema", "test")

	handler.GetTablesByBaseId(c)
	assert.NotEqual(t, http.StatusOK, w.Code)
}

func TestBaseHandler_AddBaseImage_MissingID(t *testing.T) {
	handler := handlers.NewBaseHandler(nil)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/bases//image", nil)
	c.Params = gin.Params{{Key: "id", Value: ""}}

	handler.AddBaseImage(c)
	assert.NotEqual(t, http.StatusOK, w.Code)
}

func TestBaseHandler_AddBaseImage_MissingFile(t *testing.T) {
	handler := handlers.NewBaseHandler(nil)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/bases/"+testBaseID+"/image", nil)
	c.Params = gin.Params{{Key: "id", Value: testBaseID}}

	handler.AddBaseImage(c)
	assert.NotEqual(t, http.StatusOK, w.Code)
}

func TestBaseHandler_AddBaseImage_Success(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockService := mocks.NewMockBaseManagementService(ctrl)
	mockService.EXPECT().AddBaseImage(gomock.Any(), "test", testBaseID, gomock.Any(), "user123").Return(tenant.Base{}, nil)
	handler := handlers.NewBaseHandler(mockService)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("image", "img.png")
	_, _ = part.Write([]byte("fake"))
	_ = writer.Close()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/bases/"+testBaseID+"/image", body)
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	c.Params = gin.Params{{Key: "id", Value: testBaseID}}
	c.Set("schema", "test")
	c.Set("user_id", "user123")

	handler.AddBaseImage(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestBaseHandler_RemoveBaseImage_MissingID(t *testing.T) {
	handler := handlers.NewBaseHandler(nil)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("DELETE", "/bases//image", nil)
	c.Params = gin.Params{{Key: "id", Value: ""}}

	handler.RemoveBaseImage(c)
	assert.NotEqual(t, http.StatusOK, w.Code)
}

func TestBaseHandler_RemoveBaseImage_Success(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockService := mocks.NewMockBaseManagementService(ctrl)
	mockService.EXPECT().RemoveBaseImage(gomock.Any(), "test", testBaseID, "user123").Return(tenant.Base{}, nil)
	handler := handlers.NewBaseHandler(mockService)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("DELETE", "/bases/"+testBaseID+"/image", nil)
	c.Params = gin.Params{{Key: "id", Value: testBaseID}}
	c.Set("schema", "test")
	c.Set("user_id", "user123")

	handler.RemoveBaseImage(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestBaseHandler_CreateBase_ImageTooLarge(t *testing.T) {
	handler := handlers.NewBaseHandler(nil)

	// Create a large file (6MB) that exceeds the 5MB limit
	largeFileContent := bytes.Repeat([]byte("x"), 6*1024*1024)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	_ = writer.WriteField("title", "Test Base")
	_ = writer.WriteField("workspace_id", "w1")
	part, _ := writer.CreateFormFile("image", "large.png")
	_, _ = part.Write(largeFileContent)
	_ = writer.Close()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/bases", body)
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	c.Set("schema", "test")
	c.Set("user_id", "user123")

	handler.CreateBase(c)
	assert.NotEqual(t, http.StatusOK, w.Code)
}

func TestBaseHandler_UpdateBase_ImageTooLarge(t *testing.T) {
	handler := handlers.NewBaseHandler(nil)

	// Create a large file (6MB) that exceeds the 5MB limit
	largeFileContent := bytes.Repeat([]byte("x"), 6*1024*1024)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	_ = writer.WriteField("title", "Updated Base")
	part, _ := writer.CreateFormFile("image", "large.png")
	_, _ = part.Write(largeFileContent)
	_ = writer.Close()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("PUT", "/bases/"+testBaseID, body)
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	c.Params = gin.Params{{Key: "id", Value: testBaseID}}
	c.Set("schema", "test")
	c.Set("user_id", "user123")

	handler.UpdateBase(c)
	assert.NotEqual(t, http.StatusOK, w.Code)
}

func TestBaseHandler_AddBaseImage_ImageTooLarge(t *testing.T) {
	handler := handlers.NewBaseHandler(nil)

	// Create a large file (6MB) that exceeds the 5MB limit
	largeFileContent := bytes.Repeat([]byte("x"), 6*1024*1024)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("image", "large.png")
	_, _ = part.Write(largeFileContent)
	_ = writer.Close()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/bases/"+testBaseID+"/image", body)
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	c.Params = gin.Params{{Key: "id", Value: testBaseID}}
	c.Set("schema", "test")
	c.Set("user_id", "user123")

	handler.AddBaseImage(c)
	assert.NotEqual(t, http.StatusOK, w.Code)
}

func newBaseMultipartContext(t *testing.T, method, path string, fields map[string]string) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	for k, v := range fields {
		_ = writer.WriteField(k, v)
	}
	_ = writer.Close()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, path, body)
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	c.Set("schema", "test")
	c.Set("user_id", "user123")
	return c, w
}

func TestBaseHandler_CreateBase_WithMeta(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockService := mocks.NewMockBaseManagementService(ctrl)
	mockService.EXPECT().CreateBaseWithImage(gomock.Any(), gomock.Any(), "test", "user123", gomock.Any()).
		DoAndReturn(func(_ context.Context, req dto.CreateBaseRequest, _ string, _ string, _ *multipart.FileHeader) (tenant.Base, error) {
			assert.Equal(t, "#fff", req.Meta["color"])
			return tenant.Base{}, nil
		})
	handler := handlers.NewBaseHandler(mockService)

	c, w := newBaseMultipartContext(t, "POST", "/bases", map[string]string{
		"title":        "Base",
		"workspace_id": "w1",
		"meta":         `{"color":"#fff"}`,
	})

	handler.CreateBase(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestBaseHandler_CreateBase_InvalidMeta(t *testing.T) {
	cases := map[string]string{
		"malformed": `{not-json`,
		"array":     `[1,2]`,
		"null":      `null`,
	}
	for name, meta := range cases {
		t.Run(name, func(t *testing.T) {
			handler := handlers.NewBaseHandler(nil)
			c, w := newBaseMultipartContext(t, "POST", "/bases", map[string]string{
				"title":        "Base",
				"workspace_id": "w1",
				"meta":         meta,
			})

			handler.CreateBase(c)
			assert.NotEqual(t, http.StatusOK, w.Code)
		})
	}
}

func TestBaseHandler_CreateBase_MissingWorkspace(t *testing.T) {
	handler := handlers.NewBaseHandler(nil)
	c, w := newBaseMultipartContext(t, "POST", "/bases", map[string]string{"title": "Base"})

	handler.CreateBase(c)
	assert.NotEqual(t, http.StatusOK, w.Code)
}

func TestBaseHandler_UpdateBase_WithMeta(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockService := mocks.NewMockBaseManagementService(ctrl)
	mockService.EXPECT().GetBaseByID(gomock.Any(), "test", testBaseID).Return(tenant.Base{}, nil)
	mockService.EXPECT().UpdateBase(gomock.Any(), "test", testBaseID, gomock.Any(), "user123", gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, _ string, _ string, req dto.BaseUpdate, _ string, _ *multipart.FileHeader, _ string) (tenant.Base, error) {
			if assert.NotNil(t, req.Meta) {
				assert.Equal(t, "#000", (*req.Meta)["color"])
			}
			return tenant.Base{}, nil
		})
	handler := handlers.NewBaseHandler(mockService)

	c, w := newBaseMultipartContext(t, "PUT", "/bases/"+testBaseID, map[string]string{
		"meta": `{"color":"#000"}`,
	})
	c.Params = gin.Params{{Key: "id", Value: testBaseID}}

	handler.UpdateBase(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestBaseHandler_UpdateBase_InvalidMeta(t *testing.T) {
	handler := handlers.NewBaseHandler(nil)
	c, w := newBaseMultipartContext(t, "PUT", "/bases/"+testBaseID, map[string]string{
		"meta": `{not-json`,
	})
	c.Params = gin.Params{{Key: "id", Value: testBaseID}}

	handler.UpdateBase(c)
	assert.NotEqual(t, http.StatusOK, w.Code)
}

func TestBaseHandler_UpdateBase_EmptyTitle(t *testing.T) {
	handler := handlers.NewBaseHandler(nil)
	c, w := newBaseMultipartContext(t, "PUT", "/bases/"+testBaseID, map[string]string{
		"title": "   ",
	})
	c.Params = gin.Params{{Key: "id", Value: testBaseID}}

	handler.UpdateBase(c)
	assert.NotEqual(t, http.StatusOK, w.Code)
}
