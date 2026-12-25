package contract

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"
)

func TestHumaConfigForRaisesDefaultMaxBodyBytes(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	router := gin.New()
	api := humagin.New(router, HumaConfigFor("body-limit", "0.0.0", false))

	type createBody struct {
		X string `json:"x"`
	}
	type createInput struct {
		Body createBody
	}
	type createOutput struct {
		Body Data[createBody]
	}
	huma.Register(api, huma.Operation{
		OperationID: "create-thing",
		Method:      http.MethodPost,
		Path:        "/things",
	}, func(_ context.Context, input *createInput) (*createOutput, error) {
		return &createOutput{Body: Data[createBody]{Data: input.Body}}, nil
	})

	op := api.OpenAPI().Paths["/things"].Post
	if op == nil {
		t.Fatal("registered POST /things missing from OpenAPI")
	}
	if op.MaxBodyBytes != MaxRequestBodyBytes {
		t.Fatalf("MaxBodyBytes = %d, want %d (Huma default raised to the framework cap)", op.MaxBodyBytes, MaxRequestBodyBytes)
	}
}

func TestHumaConfigForKeepsExplicitNonDefaultMaxBodyBytes(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	router := gin.New()
	api := humagin.New(router, HumaConfigFor("body-limit", "0.0.0", false))

	const ownBytes int64 = 3 << 20
	type createBody struct {
		X string `json:"x"`
	}
	type createInput struct {
		Body createBody
	}
	type createOutput struct {
		Body Data[createBody]
	}
	huma.Register(api, huma.Operation{
		OperationID:  "create-capped",
		Method:       http.MethodPost,
		Path:         "/capped",
		MaxBodyBytes: ownBytes,
	}, func(_ context.Context, input *createInput) (*createOutput, error) {
		return &createOutput{Body: Data[createBody]{Data: input.Body}}, nil
	})

	op := api.OpenAPI().Paths["/capped"].Post
	if op == nil {
		t.Fatal("registered POST /capped missing from OpenAPI")
	}
	if op.MaxBodyBytes != ownBytes {
		t.Fatalf("MaxBodyBytes = %d, want %d (explicit non-default limit kept)", op.MaxBodyBytes, ownBytes)
	}
}

func TestHumaConfigForKeepsExplicitMultipartMaxBodyBytes(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	router := gin.New()
	api := humagin.New(router, HumaConfigFor("body-limit", "0.0.0", false))

	type uploadBody struct {
		File huma.FormFile `form:"file"`
	}
	type uploadInput struct {
		RawBody huma.MultipartFormFiles[uploadBody]
	}
	type uploadOutput struct {
		Body Data[struct{}]
	}
	huma.Register(api, huma.Operation{
		OperationID:  "upload-capped",
		Method:       http.MethodPost,
		Path:         "/upload",
		MaxBodyBytes: humaDefaultMaxBodyBytes,
	}, func(_ context.Context, _ *uploadInput) (*uploadOutput, error) {
		return &uploadOutput{}, nil
	})

	op := api.OpenAPI().Paths["/upload"].Post
	if op == nil {
		t.Fatal("registered POST /upload missing from OpenAPI")
	}
	if op.MaxBodyBytes != humaDefaultMaxBodyBytes {
		t.Fatalf("multipart MaxBodyBytes = %d, want explicit %d kept", op.MaxBodyBytes, humaDefaultMaxBodyBytes)
	}
}

func TestHumaConfigForEnforcesExplicitMultipartLimit(t *testing.T) {
	Install(InstallOptions{})

	gin.SetMode(gin.TestMode)
	router := gin.New()
	api := humagin.New(router, HumaConfigFor("body-limit", "0.0.0", false))

	type uploadBody struct {
		File huma.FormFile `form:"file"`
	}
	type uploadInput struct {
		RawBody huma.MultipartFormFiles[uploadBody]
	}
	type uploadOutput struct {
		Body Data[struct{}]
	}
	huma.Register(api, huma.Operation{
		OperationID:  "upload-enforced",
		Method:       http.MethodPost,
		Path:         "/upload-enforced",
		MaxBodyBytes: humaDefaultMaxBodyBytes,
	}, func(_ context.Context, _ *uploadInput) (*uploadOutput, error) {
		return &uploadOutput{}, nil
	})

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "big.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(bytes.Repeat([]byte("a"), 2<<20)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/upload-enforced", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("multipart status = %d, want 413 at the explicit 1 MiB cap", rec.Code)
	}
}

func TestHumaConfigForHiddenOperationKeepsHumaDefault(t *testing.T) {
	Install(InstallOptions{})

	gin.SetMode(gin.TestMode)
	router := gin.New()
	api := humagin.New(router, HumaConfigFor("body-limit", "0.0.0", false))

	type createBody struct {
		X string `json:"x"`
	}
	type createInput struct {
		Body createBody
	}
	type createOutput struct {
		Body Data[createBody]
	}
	huma.Register(api, huma.Operation{
		OperationID: "hidden-big",
		Method:      http.MethodPost,
		Path:        "/hidden-big",
		Hidden:      true,
	}, func(_ context.Context, input *createInput) (*createOutput, error) {
		return &createOutput{Body: Data[createBody]{Data: input.Body}}, nil
	})

	twoMiB := `{"x":"` + strings.Repeat("a", 2<<20) + `"}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/hidden-big", strings.NewReader(twoMiB))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("hidden operation status = %d, want 413 (OnAddOperation does not run)", rec.Code)
	}
}

func TestHumaConfigForGroupedOperationKeepsHumaDefault(t *testing.T) {
	Install(InstallOptions{})

	gin.SetMode(gin.TestMode)
	router := gin.New()
	api := humagin.New(router, HumaConfigFor("body-limit", "0.0.0", false))
	group := huma.NewGroup(api, "/v1")

	type createBody struct {
		X string `json:"x"`
	}
	type createInput struct {
		Body createBody
	}
	type createOutput struct {
		Body Data[createBody]
	}
	huma.Register(group, huma.Operation{
		OperationID: "grouped-big",
		Method:      http.MethodPost,
		Path:        "/grouped-big",
	}, func(_ context.Context, input *createInput) (*createOutput, error) {
		return &createOutput{Body: Data[createBody]{Data: input.Body}}, nil
	})

	op := api.OpenAPI().Paths["/v1/grouped-big"].Post
	if op == nil {
		t.Fatal("registered POST /v1/grouped-big missing from OpenAPI")
	}
	if op.MaxBodyBytes != MaxRequestBodyBytes {
		t.Fatalf("grouped OpenAPI MaxBodyBytes = %d, want %d; the handler still enforces 1 MiB", op.MaxBodyBytes, MaxRequestBodyBytes)
	}

	twoMiB := `{"x":"` + strings.Repeat("a", 2<<20) + `"}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/grouped-big", strings.NewReader(twoMiB))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("grouped operation status = %d, want 413 (the handler keeps Huma's 1 MiB default)", rec.Code)
	}
}

func TestHumaConfigForAllowsTwoMiBBody(t *testing.T) {
	Install(InstallOptions{})

	gin.SetMode(gin.TestMode)
	router := gin.New()
	api := humagin.New(router, HumaConfigFor("body-limit", "0.0.0", false))

	type createBody struct {
		X string `json:"x"`
	}
	type createInput struct {
		Body createBody
	}
	type createOutput struct {
		Body Data[createBody]
	}
	handlerRan := false
	huma.Register(api, huma.Operation{
		OperationID: "create-big",
		Method:      http.MethodPost,
		Path:        "/big",
	}, func(_ context.Context, input *createInput) (*createOutput, error) {
		handlerRan = true
		return &createOutput{Body: Data[createBody]{Data: input.Body}}, nil
	})

	twoMiB := `{"x":"` + strings.Repeat("a", 2<<20) + `"}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/big", strings.NewReader(twoMiB))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	if !handlerRan {
		t.Fatal("handler did not run for a 2 MiB body under the raised cap")
	}
}

func TestHumaConfigForDocumentedMultipartWithoutMultipartRawBodyKeepsDefault(t *testing.T) {
	Install(InstallOptions{})

	gin.SetMode(gin.TestMode)
	router := gin.New()
	api := humagin.New(router, HumaConfigFor("body-limit", "0.0.0", false))

	type rawInput struct {
		RawBody []byte
	}
	type rawOutput struct {
		Body Data[struct{}]
	}
	huma.Register(api, huma.Operation{
		OperationID: "raw-multipart",
		Method:      http.MethodPost,
		Path:        "/raw-multipart",
		RequestBody: &huma.RequestBody{Content: map[string]*huma.MediaType{
			"multipart/form-data": {Schema: &huma.Schema{Type: "object"}},
		}},
	}, func(_ context.Context, _ *rawInput) (*rawOutput, error) {
		return &rawOutput{}, nil
	})

	op := api.OpenAPI().Paths["/raw-multipart"].Post
	if op == nil {
		t.Fatal("registered POST /raw-multipart missing from OpenAPI")
	}
	if op.MaxBodyBytes != humaDefaultMaxBodyBytes {
		t.Fatalf("documented multipart MaxBodyBytes = %d, want Huma default %d left alone", op.MaxBodyBytes, humaDefaultMaxBodyBytes)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/raw-multipart", strings.NewReader(strings.Repeat("a", 2<<20)))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("documented multipart status = %d, want 413 at Huma's 1 MiB default", rec.Code)
	}
}

func TestCodeForHTTPStatusMapsRequestEntityTooLarge(t *testing.T) {
	t.Parallel()

	if got := codeForHTTPStatus(http.StatusRequestEntityTooLarge); got != CodePayloadTooLarge {
		t.Fatalf("codeForHTTPStatus(413) = %q, want %q", got, CodePayloadTooLarge)
	}
	code, _ := classifyError(http.StatusRequestEntityTooLarge, "request body is too large limit=1048576 bytes")
	if code != CodePayloadTooLarge {
		t.Fatalf("classifyError(413) code = %q, want %q", code, CodePayloadTooLarge)
	}
}
