package atlassian

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SeniorPomidorro/suptech-go-kit/pkg/transport"
)

func TestGetObjectBuildsAssetsURL(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wantPath := "/ex/jira/cloud-1/jsm/assets/workspace/ws-9/v1/object/42"
		if r.URL.Path != wantPath {
			t.Fatalf("unexpected path: got=%s want=%s", r.URL.Path, wantPath)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"42","label":"Server-42"}`))
	}))
	defer srv.Close()

	client, err := NewClient(
		WithBaseURL(srv.URL),
		WithCloudBaseURL(srv.URL),
		WithAssetsCloudID("cloud-1"),
		WithAssetsWorkspaceID("ws-9"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	object, err := client.Assets().GetObject(context.Background(), "42")
	if err != nil {
		t.Fatalf("GetObject failed: %v", err)
	}
	if object.ID != "42" {
		t.Fatalf("unexpected object id: %q", object.ID)
	}
}

func TestSearchObjectsAQLFetchAll(t *testing.T) {
	t.Parallel()

	requestCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount++
		if r.URL.Path != "/ex/jira/cloud-7/jsm/assets/workspace/ws-7/v1/object/aql" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}

		// qlQuery must be in the request body
		var payload struct {
			Query string `json:"qlQuery"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatalf("decode payload: %v", err)
		}
		if payload.Query != "Name LIKE server*" {
			t.Fatalf("unexpected query: %q", payload.Query)
		}

		// startAt and maxResults must be query parameters
		startAt := r.URL.Query().Get("startAt")
		maxResults := r.URL.Query().Get("maxResults")
		if maxResults != "2" {
			t.Fatalf("unexpected maxResults query param: %q", maxResults)
		}

		w.Header().Set("Content-Type", "application/json")
		if startAt == "0" {
			_, _ = w.Write([]byte(`{"startAt":0,"maxResults":2,"total":3,"isLast":false,"values":[{"id":"1"},{"id":"2"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"startAt":2,"maxResults":2,"total":3,"isLast":true,"values":[{"id":"3"}]}`))
	}))
	defer srv.Close()

	client, err := NewClient(
		WithBaseURL(srv.URL),
		WithCloudBaseURL(srv.URL),
		WithAssetsCloudID("cloud-7"),
		WithAssetsWorkspaceID("ws-7"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	result, err := client.Assets().SearchObjectsAQL(context.Background(), "Name LIKE server*", &AssetsSearchOptions{
		PageSize: 2,
		FetchAll: true,
	})
	if err != nil {
		t.Fatalf("SearchObjectsAQL failed: %v", err)
	}
	if len(result.Values) != 3 {
		t.Fatalf("expected 3 objects, got %d", len(result.Values))
	}
	if requestCount != 2 {
		t.Fatalf("expected 2 paginated requests, got %d", requestCount)
	}
}

func TestAssetsPathRequiresCloudAndWorkspace(t *testing.T) {
	t.Parallel()

	clientCloudMissing, err := NewClient(
		WithBaseURL("https://example.atlassian.net"),
		WithAssetsWorkspaceID("ws-1"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	_, err = clientCloudMissing.Assets().GetObject(context.Background(), "1")
	if err == nil || !strings.Contains(err.Error(), "assets cloud ID is required") {
		t.Fatalf("expected cloud ID error, got: %v", err)
	}

	clientWorkspaceMissing, err := NewClient(
		WithBaseURL("https://example.atlassian.net"),
		WithAssetsCloudID("cloud-1"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	_, err = clientWorkspaceMissing.Assets().GetObject(context.Background(), "1")
	if err == nil || !strings.Contains(err.Error(), "assets workspace ID is required") {
		t.Fatalf("expected workspace ID error, got: %v", err)
	}
}

func TestAssetsSearchResultFindMethods(t *testing.T) {
	t.Parallel()

	result := &AssetsSearchResult{
		Values: []AssetObject{
			{ID: "1", ObjectKey: "KEY-1", Label: "Server 1"},
			{ID: "2", ObjectKey: "KEY-2", Label: "Server 2"},
			{ID: "3", ObjectKey: "KEY-3", Label: "Database"},
		},
	}

	t.Run("FindObjectByID", func(t *testing.T) {
		obj := result.FindObjectByID("2")
		if obj == nil {
			t.Fatal("expected to find object")
		}
		if obj.ID != "2" || obj.Label != "Server 2" {
			t.Errorf("unexpected object: %+v", obj)
		}

		notFound := result.FindObjectByID("999")
		if notFound != nil {
			t.Error("expected nil for non-existent ID")
		}
	})

	t.Run("FindObjectByKey", func(t *testing.T) {
		obj := result.FindObjectByKey("KEY-3")
		if obj == nil {
			t.Fatal("expected to find object")
		}
		if obj.ObjectKey != "KEY-3" || obj.Label != "Database" {
			t.Errorf("unexpected object: %+v", obj)
		}

		notFound := result.FindObjectByKey("KEY-999")
		if notFound != nil {
			t.Error("expected nil for non-existent key")
		}
	})

	t.Run("FindObjectByLabel", func(t *testing.T) {
		obj := result.FindObjectByLabel("Server 1")
		if obj == nil {
			t.Fatal("expected to find object")
		}
		if obj.Label != "Server 1" || obj.ID != "1" {
			t.Errorf("unexpected object: %+v", obj)
		}

		notFound := result.FindObjectByLabel("NonExistent")
		if notFound != nil {
			t.Error("expected nil for non-existent label")
		}
	})

	t.Run("NilReceiver", func(t *testing.T) {
		var nilRes *AssetsSearchResult
		if nilRes.FindObjectByID("1") != nil || nilRes.FindObjectByKey("KEY-1") != nil || nilRes.FindObjectByLabel("Server 1") != nil {
			t.Fatal("expected nil results for nil AssetsSearchResult receiver")
		}
	})

}

func TestAssetObjectAttributeMethods(t *testing.T) {
	t.Parallel()

	obj := &AssetObject{
		ID:    "911",
		Label: "Test Object",
		Attributes: []AssetObjectAttr{
			{
				ObjectTypeAttributeID: "402",
				ObjectAttributeValues: []AssetAttributeValue{
					{DisplayValue: "ServiceDesk Team", Value: "ServiceDesk Team"},
				},
			},
			{
				ObjectTypeAttributeID: "454",
				ObjectAttributeValues: []AssetAttributeValue{
					{
						DisplayValue: "John Doe",
						SearchValue:  "abc123def456",
						User: &AssetAttributeUser{
							DisplayName:  "John Doe",
							EmailAddress: "john.doe@example.com",
							Key:          "abc123def456",
						},
					},
				},
			},
			{
				ObjectTypeAttributeID: "449",
				ObjectAttributeValues: []AssetAttributeValue{
					{DisplayValue: "Value 1", Value: "v1"},
					{DisplayValue: "Value 2", Value: "v2"},
				},
			},
		},
	}

	t.Run("GetAttributeByID", func(t *testing.T) {
		attr := obj.GetAttributeByID("402")
		if attr == nil {
			t.Fatal("expected to find attribute")
		}
		if attr.ObjectTypeAttributeID != "402" {
			t.Errorf("unexpected attribute ID: %s", attr.ObjectTypeAttributeID)
		}
		if len(attr.ObjectAttributeValues) != 1 {
			t.Errorf("expected 1 value, got %d", len(attr.ObjectAttributeValues))
		}

		notFound := obj.GetAttributeByID("999")
		if notFound != nil {
			t.Error("expected nil for non-existent attribute ID")
		}
	})

	t.Run("GetAttributeValues", func(t *testing.T) {
		values := obj.GetAttributeValues("449")
		if len(values) != 2 {
			t.Fatalf("expected 2 values, got %d", len(values))
		}
		if values[0].DisplayValue != "Value 1" || values[1].DisplayValue != "Value 2" {
			t.Errorf("unexpected values: %+v", values)
		}

		notFound := obj.GetAttributeValues("999")
		if notFound != nil {
			t.Error("expected nil for non-existent attribute ID")
		}
	})

	t.Run("GetAttributeValues with User", func(t *testing.T) {
		values := obj.GetAttributeValues("454")
		if len(values) != 1 {
			t.Fatalf("expected 1 value, got %d", len(values))
		}
		if values[0].User == nil {
			t.Fatal("expected user to be present")
		}
		if values[0].User.EmailAddress != "john.doe@example.com" {
			t.Errorf("unexpected email: %s", values[0].User.EmailAddress)
		}
	})

	t.Run("GetAttributeValue", func(t *testing.T) {
		if got := obj.GetAttributeValue("402"); got != "ServiceDesk Team" {
			t.Errorf("expected %q, got %q", "ServiceDesk Team", got)
		}
		if got := obj.GetAttributeValue("449"); got != "v1" {
			t.Errorf("expected first value %q, got %q", "v1", got)
		}
		if got := obj.GetAttributeValue("454"); got != "" {
			t.Errorf("expected empty string for user attribute, got %q", got)
		}
		if got := obj.GetAttributeValue("999"); got != "" {
			t.Errorf("expected empty string for missing attribute, got %q", got)
		}
	})

	t.Run("GetAttributeDisplayValue", func(t *testing.T) {
		if got := obj.GetAttributeDisplayValue("402"); got != "ServiceDesk Team" {
			t.Errorf("expected %q, got %q", "ServiceDesk Team", got)
		}
		if got := obj.GetAttributeDisplayValue("454"); got != "John Doe" {
			t.Errorf("expected %q, got %q", "John Doe", got)
		}
		if got := obj.GetAttributeDisplayValue("449"); got != "Value 1" {
			t.Errorf("expected first display value %q, got %q", "Value 1", got)
		}
		if got := obj.GetAttributeDisplayValue("999"); got != "" {
			t.Errorf("expected empty string for missing attribute, got %q", got)
		}
	})
}

func TestCreateObject(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("unexpected method: %s", r.Method)
		}
		if r.URL.Path != "/ex/jira/cloud-1/jsm/assets/workspace/ws-1/v1/object/create" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}

		var payload CreateAssetObjectRequest
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatalf("decode payload: %v", err)
		}

		if payload.ObjectTypeID != "123" {
			t.Fatalf("unexpected objectTypeId: %q", payload.ObjectTypeID)
		}
		if len(payload.Attributes) != 2 {
			t.Fatalf("expected 2 attributes, got %d", len(payload.Attributes))
		}
		if payload.Attributes[0].ObjectTypeAttributeID != "135" {
			t.Fatalf("unexpected first attribute ID: %q", payload.Attributes[0].ObjectTypeAttributeID)
		}
		if len(payload.Attributes[0].ObjectAttributeValues) != 1 {
			t.Fatalf("expected 1 value in first attribute, got %d", len(payload.Attributes[0].ObjectAttributeValues))
		}
		if payload.Attributes[0].ObjectAttributeValues[0].Value != "NY-1" {
			t.Fatalf("unexpected value: %q", payload.Attributes[0].ObjectAttributeValues[0].Value)
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"999","objectKey":"OBJ-999","label":"Created Object"}`))
	}))
	defer srv.Close()

	client, err := NewClient(
		WithBaseURL(srv.URL),
		WithCloudBaseURL(srv.URL),
		WithAssetsCloudID("cloud-1"),
		WithAssetsWorkspaceID("ws-1"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	payload := &CreateAssetObjectRequest{
		ObjectTypeID: "123",
		Attributes: []CreateAssetObjectAttribute{
			{
				ObjectTypeAttributeID: "135",
				ObjectAttributeValues: []CreateAssetAttributeValue{
					{Value: "NY-1"},
				},
			},
			{
				ObjectTypeAttributeID: "144",
				ObjectAttributeValues: []CreateAssetAttributeValue{
					{Value: "99"},
				},
			},
		},
	}

	object, err := client.Assets().CreateObject(context.Background(), payload)
	if err != nil {
		t.Fatalf("CreateObject failed: %v", err)
	}
	if object.ID != "999" {
		t.Fatalf("unexpected object ID: %q", object.ID)
	}
	if object.ObjectKey != "OBJ-999" {
		t.Fatalf("unexpected object key: %q", object.ObjectKey)
	}
}

func TestCreateObjectValidation(t *testing.T) {
	t.Parallel()

	client, err := NewClient(
		WithBaseURL("https://example.atlassian.net"),
		WithAssetsCloudID("cloud-1"),
		WithAssetsWorkspaceID("ws-1"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	t.Run("nil payload", func(t *testing.T) {
		_, err := client.Assets().CreateObject(context.Background(), nil)
		if err == nil || !strings.Contains(err.Error(), "payload is required") {
			t.Fatalf("expected payload error, got: %v", err)
		}
	})

	t.Run("empty objectTypeId", func(t *testing.T) {
		_, err := client.Assets().CreateObject(context.Background(), &CreateAssetObjectRequest{})
		if err == nil || !strings.Contains(err.Error(), "objectTypeId is required") {
			t.Fatalf("expected objectTypeId error, got: %v", err)
		}
	})
}

func TestUpdateObject(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			t.Fatalf("unexpected method: %s", r.Method)
		}
		if r.URL.Path != "/ex/jira/cloud-1/jsm/assets/workspace/ws-1/v1/object/42" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}

		var payload UpdateAssetObjectRequest
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatalf("decode payload: %v", err)
		}

		if len(payload.Attributes) != 1 {
			t.Fatalf("expected 1 attribute, got %d", len(payload.Attributes))
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"42","objectKey":"OBJ-42","label":"Updated Object"}`))
	}))
	defer srv.Close()

	client, err := NewClient(
		WithBaseURL(srv.URL),
		WithCloudBaseURL(srv.URL),
		WithAssetsCloudID("cloud-1"),
		WithAssetsWorkspaceID("ws-1"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	payload := &UpdateAssetObjectRequest{
		Attributes: []CreateAssetObjectAttribute{
			{
				ObjectTypeAttributeID: "135",
				ObjectAttributeValues: []CreateAssetAttributeValue{
					{Value: "NY-2"},
				},
			},
		},
	}

	object, err := client.Assets().UpdateObject(context.Background(), "42", payload)
	if err != nil {
		t.Fatalf("UpdateObject failed: %v", err)
	}
	if object.ID != "42" {
		t.Fatalf("unexpected object ID: %q", object.ID)
	}
}

func TestUpdateObjectValidation(t *testing.T) {
	t.Parallel()

	client, err := NewClient(
		WithBaseURL("https://example.atlassian.net"),
		WithAssetsCloudID("cloud-1"),
		WithAssetsWorkspaceID("ws-1"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	t.Run("empty objectId", func(t *testing.T) {
		_, err := client.Assets().UpdateObject(context.Background(), "", &UpdateAssetObjectRequest{})
		if err == nil || !strings.Contains(err.Error(), "object ID is required") {
			t.Fatalf("expected object ID error, got: %v", err)
		}
	})

	t.Run("nil payload", func(t *testing.T) {
		_, err := client.Assets().UpdateObject(context.Background(), "42", nil)
		if err == nil || !strings.Contains(err.Error(), "payload is required") {
			t.Fatalf("expected payload error, got: %v", err)
		}
	})
}

func TestDeleteObject(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			t.Fatalf("unexpected method: %s", r.Method)
		}
		if r.URL.Path != "/ex/jira/cloud-1/jsm/assets/workspace/ws-1/v1/object/42" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	client, err := NewClient(
		WithBaseURL(srv.URL),
		WithCloudBaseURL(srv.URL),
		WithAssetsCloudID("cloud-1"),
		WithAssetsWorkspaceID("ws-1"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	err = client.Assets().DeleteObject(context.Background(), "42")
	if err != nil {
		t.Fatalf("DeleteObject failed: %v", err)
	}
}

func TestNewCreateAssetObjectRequest(t *testing.T) {
	t.Parallel()

	input := AssetObjectInput{
		ObjectTypeID: "123",
		Attributes: []AssetAttributeInput{
			{
				ObjectTypeAttributeID: "135",
				Values:                []string{"NY-1", "NY-2"},
			},
			{
				ObjectTypeAttributeID: "144",
				Values:                []string{"99"},
			},
		},
	}

	req := NewCreateAssetObjectRequest(input)

	if req.ObjectTypeID != "123" {
		t.Fatalf("unexpected objectTypeId: %q", req.ObjectTypeID)
	}
	if len(req.Attributes) != 2 {
		t.Fatalf("expected 2 attributes, got %d", len(req.Attributes))
	}
	if req.Attributes[0].ObjectTypeAttributeID != "135" {
		t.Fatalf("unexpected first attribute ID: %q", req.Attributes[0].ObjectTypeAttributeID)
	}
	if len(req.Attributes[0].ObjectAttributeValues) != 2 {
		t.Fatalf("expected 2 values in first attribute, got %d", len(req.Attributes[0].ObjectAttributeValues))
	}
	if req.Attributes[0].ObjectAttributeValues[0].Value != "NY-1" {
		t.Fatalf("unexpected first value: %q", req.Attributes[0].ObjectAttributeValues[0].Value)
	}
	if req.Attributes[0].ObjectAttributeValues[1].Value != "NY-2" {
		t.Fatalf("unexpected second value: %q", req.Attributes[0].ObjectAttributeValues[1].Value)
	}
	if len(req.Attributes[1].ObjectAttributeValues) != 1 {
		t.Fatalf("expected 1 value in second attribute, got %d", len(req.Attributes[1].ObjectAttributeValues))
	}
}

func TestGetSchemaObjectTypes(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Fatalf("unexpected method: %s", r.Method)
		}
		wantPath := "/ex/jira/cloud-1/jsm/assets/workspace/ws-1/v1/objectschema/6/objecttypes/flat"
		if r.URL.Path != wantPath {
			t.Fatalf("unexpected path: got=%s want=%s", r.URL.Path, wantPath)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{"id":"1","name":"Server","objectCount":42,"position":0},
			{"id":"2","name":"Database","objectCount":15,"position":1},
			{"id":"3","name":"Network Device","objectCount":7,"position":2}
		]`))
	}))
	defer srv.Close()

	client, err := NewClient(
		WithBaseURL(srv.URL),
		WithCloudBaseURL(srv.URL),
		WithAssetsCloudID("cloud-1"),
		WithAssetsWorkspaceID("ws-1"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	entries, err := client.Assets().GetSchemaObjectTypes(context.Background(), "6")
	if err != nil {
		t.Fatalf("GetSchemaObjectTypes failed: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(entries))
	}
	if entries[0].ID != "1" || entries[0].Name != "Server" || entries[0].ObjectCount != 42 {
		t.Fatalf("unexpected first entry: %+v", entries[0])
	}
	if entries[1].ID != "2" || entries[1].Name != "Database" || entries[1].ObjectCount != 15 {
		t.Fatalf("unexpected second entry: %+v", entries[1])
	}
	if entries[2].Position != 2 {
		t.Fatalf("unexpected third entry position: %d", entries[2].Position)
	}
}

func TestGetSchemaObjectTypesValidation(t *testing.T) {
	t.Parallel()

	client, err := NewClient(
		WithBaseURL("https://example.atlassian.net"),
		WithAssetsCloudID("cloud-1"),
		WithAssetsWorkspaceID("ws-1"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	_, err = client.Assets().GetSchemaObjectTypes(context.Background(), "")
	if err == nil || !strings.Contains(err.Error(), "schema ID is required") {
		t.Fatalf("expected schema ID error, got: %v", err)
	}
}

func TestListObjectSchemas(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Fatalf("unexpected method: %s", r.Method)
		}
		wantPath := "/ex/jira/cloud-1/jsm/assets/workspace/ws-1/v1/objectschema/list"
		if r.URL.Path != wantPath {
			t.Fatalf("unexpected path: got=%s want=%s", r.URL.Path, wantPath)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"values":[
			{"id":"6","name":"IT Assets","objectSchemaKey":"ITA","objectCount":100,"objectTypeCount":5},
			{"id":"7","name":"HR Assets","objectSchemaKey":"HRA","objectCount":50,"objectTypeCount":3}
		]}`))
	}))
	defer srv.Close()

	client, err := NewClient(
		WithBaseURL(srv.URL),
		WithCloudBaseURL(srv.URL),
		WithAssetsCloudID("cloud-1"),
		WithAssetsWorkspaceID("ws-1"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	list, err := client.Assets().ListObjectSchemas(context.Background())
	if err != nil {
		t.Fatalf("ListObjectSchemas failed: %v", err)
	}
	if len(list.Values) != 2 {
		t.Fatalf("expected 2 schemas, got %d", len(list.Values))
	}
	if list.Values[0].ID != "6" || list.Values[0].Name != "IT Assets" {
		t.Fatalf("unexpected first schema: %+v", list.Values[0])
	}
	if list.Values[0].ObjectSchemaKey != "ITA" {
		t.Fatalf("unexpected schema key: %q", list.Values[0].ObjectSchemaKey)
	}
	if list.Values[0].ObjectCount != 100 || list.Values[0].ObjectTypeCount != 5 {
		t.Fatalf("unexpected counts: objectCount=%d objectTypeCount=%d", list.Values[0].ObjectCount, list.Values[0].ObjectTypeCount)
	}
	if list.Values[1].ID != "7" || list.Values[1].Name != "HR Assets" {
		t.Fatalf("unexpected second schema: %+v", list.Values[1])
	}
}

func TestGetObjectTypeAttributes(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Fatalf("unexpected method: %s", r.Method)
		}
		wantPath := "/ex/jira/cloud-1/jsm/assets/workspace/ws-1/v1/objecttype/42/attributes"
		if r.URL.Path != wantPath {
			t.Fatalf("unexpected path: got=%s want=%s", r.URL.Path, wantPath)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{"id":"1","name":"Name","type":0,"defaultType":{"id":0,"name":"Text"},"editable":true,"system":true,"position":0},
			{"id":"2","name":"Owner","type":2,"editable":true,"system":false,"position":1},
			{"id":"3","name":"Parent Rack","type":1,"editable":true,"referenceObjectTypeId":"99","position":2}
		]`))
	}))
	defer srv.Close()

	client, err := NewClient(
		WithBaseURL(srv.URL),
		WithCloudBaseURL(srv.URL),
		WithAssetsCloudID("cloud-1"),
		WithAssetsWorkspaceID("ws-1"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	attrs, err := client.Assets().GetObjectTypeAttributes(context.Background(), "42")
	if err != nil {
		t.Fatalf("GetObjectTypeAttributes failed: %v", err)
	}
	if len(attrs) != 3 {
		t.Fatalf("expected 3 attributes, got %d", len(attrs))
	}
	if attrs[0].ID != "1" || attrs[0].Name != "Name" || attrs[0].Type != 0 {
		t.Fatalf("unexpected first attr: %+v", attrs[0])
	}
	if attrs[0].DefaultType == nil || attrs[0].DefaultType.ID != 0 || attrs[0].DefaultType.Name != "Text" {
		t.Fatalf("unexpected first attr default type: %+v", attrs[0].DefaultType)
	}
	if attrs[1].ID != "2" || attrs[1].Name != "Owner" || attrs[1].Type != 2 {
		t.Fatalf("unexpected second attr: %+v", attrs[1])
	}
	if attrs[2].ReferenceObjectTypeID != "99" {
		t.Fatalf("unexpected reference object type ID: %q", attrs[2].ReferenceObjectTypeID)
	}
}

func TestGetObjectTypeAttributesValidation(t *testing.T) {
	t.Parallel()

	client, err := NewClient(
		WithBaseURL("https://example.atlassian.net"),
		WithAssetsCloudID("cloud-1"),
		WithAssetsWorkspaceID("ws-1"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	_, err = client.Assets().GetObjectTypeAttributes(context.Background(), "")
	if err == nil || !strings.Contains(err.Error(), "object type ID is required") {
		t.Fatalf("expected object type ID error, got: %v", err)
	}
}

func TestNewUpdateAssetObjectRequest(t *testing.T) {
	t.Parallel()

	input := AssetObjectInput{
		ObjectTypeID: "456",
		Attributes: []AssetAttributeInput{
			{
				ObjectTypeAttributeID: "200",
				Values:                []string{"Updated Value"},
			},
		},
	}

	req := NewUpdateAssetObjectRequest(input)

	if req.ObjectTypeID != "456" {
		t.Fatalf("unexpected objectTypeId: %q", req.ObjectTypeID)
	}
	if len(req.Attributes) != 1 {
		t.Fatalf("expected 1 attribute, got %d", len(req.Attributes))
	}
	if req.Attributes[0].ObjectTypeAttributeID != "200" {
		t.Fatalf("unexpected attribute ID: %q", req.Attributes[0].ObjectTypeAttributeID)
	}
	if len(req.Attributes[0].ObjectAttributeValues) != 1 {
		t.Fatalf("expected 1 value, got %d", len(req.Attributes[0].ObjectAttributeValues))
	}
	if req.Attributes[0].ObjectAttributeValues[0].Value != "Updated Value" {
		t.Fatalf("unexpected value: %q", req.Attributes[0].ObjectAttributeValues[0].Value)
	}
}

func TestGetConnectedTickets(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wantPath := "/ex/jira/cloud-1/jsm/assets/workspace/ws-9/v1/objectconnectedtickets/2373/tickets"
		if r.URL.Path != wantPath {
			t.Fatalf("unexpected path: got=%s want=%s", r.URL.Path, wantPath)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tickets":[{"id":"971900","key":"TD-225882"}],"allTicketsQuery":"id in (971900) and resolution is empty"}`))
	}))
	defer srv.Close()

	client, err := NewClient(WithBaseURL(srv.URL), WithCloudBaseURL(srv.URL), WithAssetsCloudID("cloud-1"),
		WithAssetsWorkspaceID("ws-9"), WithTransport(transport.New()))
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	tickets, err := client.Assets().GetConnectedTickets(context.Background(), "2373")
	if err != nil {
		t.Fatalf("GetConnectedTickets failed: %v", err)
	}
	if len(tickets) != 1 || tickets[0].Key != "TD-225882" || tickets[0].ID != "971900" {
		t.Fatalf("unexpected tickets: %+v", tickets)
	}
}

func TestAssetObjectMultiValueHelpers(t *testing.T) {
	t.Parallel()

	obj := &AssetObject{
		Attributes: []AssetObjectAttr{
			{
				ObjectTypeAttributeID: "10",
				ObjectAttributeValues: []AssetAttributeValue{
					{Value: "prod"},
					{Value: ""},
					{Value: "dev"},
				},
			},
			{
				ObjectTypeAttributeID: "20",
				ObjectAttributeValues: []AssetAttributeValue{
					{ReferencedObject: &AssetReferencedObject{ID: "101"}},
					{ReferencedObject: nil},
					{ReferencedObject: &AssetReferencedObject{ID: ""}},
					{ReferencedObject: &AssetReferencedObject{ID: "102"}},
				},
			},
			{
				ObjectTypeAttributeID: "30",
				ObjectAttributeValues: []AssetAttributeValue{
					{User: &AssetAttributeUser{Key: "u-active", EmailAddress: "a@tabby.ai"}},
					{User: &AssetAttributeUser{Key: "u-deleted", IsDeleted: true}},
					{User: nil},
				},
			},
		},
	}

	gotStrings := obj.GetAttributeStringValues("10")
	if len(gotStrings) != 2 || gotStrings[0] != "prod" || gotStrings[1] != "dev" {
		t.Fatalf("unexpected string values: %v", gotStrings)
	}
	if got := obj.GetAttributeStringValues("999"); got != nil {
		t.Fatalf("expected nil for missing attr, got %v", got)
	}

	gotRefs := obj.GetAttributeReferencedIDs("20")
	if len(gotRefs) != 2 || gotRefs[0] != "101" || gotRefs[1] != "102" {
		t.Fatalf("unexpected referenced IDs: %v", gotRefs)
	}
	if got := obj.GetAttributeReferencedIDs("999"); got != nil {
		t.Fatalf("expected nil for missing refs, got %v", got)
	}

	gotUsers := obj.GetAttributeActiveUsers("30")
	if len(gotUsers) != 1 || gotUsers[0].Key != "u-active" {
		t.Fatalf("unexpected active users: %+v", gotUsers)
	}
	if got := obj.GetAttributeActiveUsers("999"); got != nil {
		t.Fatalf("expected nil for missing users, got %+v", got)
	}

	var nilObj *AssetObject
	if nilObj.GetAttributeByID("10") != nil ||
		nilObj.GetAttributeValues("10") != nil ||
		nilObj.GetAttributeValue("10") != "" ||
		nilObj.GetAttributeDisplayValue("10") != "" ||
		nilObj.GetAttributeStringValues("10") != nil ||
		nilObj.GetAttributeReferencedIDs("20") != nil ||
		nilObj.GetAttributeActiveUsers("30") != nil {
		t.Fatal("expected nil/empty results for nil AssetObject receiver")
	}
}

func TestAssetAttributesFromMap(t *testing.T) {
	t.Parallel()

	if got := AssetAttributesFromMap(nil); got != nil {
		t.Fatalf("expected nil for nil map, got %+v", got)
	}
	if got := AssetAttributesFromMap(map[string][]string{}); got != nil {
		t.Fatalf("expected nil for empty map, got %+v", got)
	}

	input := map[string][]string{
		"2296": {"prod", "dev"},
		"1998": {"monitoring-test"},
		"2127": {"15650"},
	}
	attrs := AssetAttributesFromMap(input)
	if len(attrs) != 3 {
		t.Fatalf("expected 3 attributes, got %d", len(attrs))
	}
	if attrs[0].ObjectTypeAttributeID != "1998" || attrs[1].ObjectTypeAttributeID != "2127" || attrs[2].ObjectTypeAttributeID != "2296" {
		t.Fatalf("expected sorted attribute IDs, got %+v", attrs)
	}
	if len(attrs[2].Values) != 2 || attrs[2].Values[0] != "prod" || attrs[2].Values[1] != "dev" {
		t.Fatalf("unexpected values for 2296: %+v", attrs[2])
	}

	// Mutating the caller's slice must not mutate the built attribute input.
	input["2296"][0] = "mutated"
	if attrs[2].Values[0] != "prod" {
		t.Fatalf("expected cloned slice, got %+v", attrs[2].Values)
	}

	// Nil/empty slice in map must marshal to "objectAttributeValues":[] (clears attribute in Jira Assets).
	clearReq := NewUpdateAssetObjectRequest(AssetObjectInput{
		ObjectTypeID: "132",
		Attributes:   AssetAttributesFromMap(map[string][]string{"2296": nil}),
	})
	raw, err := json.Marshal(clearReq)
	if err != nil {
		t.Fatalf("marshal clearReq: %v", err)
	}
	if !strings.Contains(string(raw), `"objectAttributeValues":[]`) {
		t.Fatalf("expected empty JSON array for cleared attribute, got %s", string(raw))
	}
}

func TestSearchObjectsAQLMaxPagesBoundary(t *testing.T) {
	t.Parallel()

	for _, maxPages := range []int{2, -1} {
		var requests atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := requests.Add(1)
			w.Header().Set("Content-Type", "application/json")
			if n == 1 {
				_, _ = w.Write([]byte(`{"startAt":0,"maxResults":1,"total":2,"isLast":false,"values":[{"id":"1"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"startAt":1,"maxResults":1,"total":2,"isLast":true,"values":[{"id":"2"}]}`))
		}))

		client, err := NewClient(
			WithBaseURL(srv.URL),
			WithCloudBaseURL(srv.URL),
			WithAssetsCloudID("cloud-7"),
			WithAssetsWorkspaceID("ws-7"),
			WithTransport(transport.New()),
		)
		if err != nil {
			srv.Close()
			t.Fatalf("new client: %v", err)
		}

		res, err := client.Assets().SearchObjectsAQL(context.Background(), "objectTypeId = 132", &AssetsSearchOptions{
			PageSize: 1,
			FetchAll: true,
			MaxPages: maxPages,
		})
		srv.Close()
		if err != nil {
			t.Fatalf("MaxPages=%d expected success, got: %v", maxPages, err)
		}
		if len(res.Values) != 2 || requests.Load() != 2 {
			t.Fatalf("MaxPages=%d unexpected result: values=%d requests=%d", maxPages, len(res.Values), requests.Load())
		}
	}
}

func TestSearchObjectsAQLMaxPagesExceeded(t *testing.T) {
	t.Parallel()

	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"startAt":0,"maxResults":1,"total":10,"isLast":false,"values":[{"id":"1"}]}`))
	}))
	defer srv.Close()

	client, err := NewClient(
		WithBaseURL(srv.URL),
		WithCloudBaseURL(srv.URL),
		WithAssetsCloudID("cloud-7"),
		WithAssetsWorkspaceID("ws-7"),
		WithTransport(transport.New()),
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	_, err = client.Assets().SearchObjectsAQL(context.Background(), "objectTypeId = 132", &AssetsSearchOptions{
		PageSize: 1,
		FetchAll: true,
		MaxPages: 2,
	})
	if err == nil || !strings.Contains(err.Error(), "max pages (2)") {
		t.Fatalf("expected max pages error, got: %v", err)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("expected 2 requests before stopping, got %d", got)
	}
}

func TestSearchObjectsAQLEdgeCases(t *testing.T) {
	t.Parallel()

	t.Run("ignores_capped_total_until_is_last", func(t *testing.T) {
		t.Parallel()

		var requests atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := requests.Add(1)
			w.Header().Set("Content-Type", "application/json")
			switch n {
			case 1:
				_, _ = w.Write([]byte(`{"startAt":0,"maxResults":1,"total":2,"isLast":false,"values":[{"id":"1"}],"objectTypeAttributes":[{"id":"10","name":"Name"},{"id":"20","name":"Owner"}]}`))
			case 2:
				// startAt reaches 2 == total (simulating Jira's 1000 cap) while isLast is still false.
				_, _ = w.Write([]byte(`{"startAt":1,"maxResults":1,"total":2,"isLast":false,"values":[{"id":"2"}],"objectTypeAttributes":[{"id":"20","name":"Owner"},{"id":"30","name":"Env"}]}`))
			default:
				_, _ = w.Write([]byte(`{"startAt":2,"maxResults":1,"total":2,"isLast":true,"values":[{"id":"3"}]}`))
			}
		}))
		defer srv.Close()

		client, err := NewClient(
			WithBaseURL(srv.URL),
			WithCloudBaseURL(srv.URL),
			WithAssetsCloudID("cloud-7"),
			WithAssetsWorkspaceID("ws-7"),
			WithTransport(transport.New()),
		)
		if err != nil {
			t.Fatalf("new client: %v", err)
		}

		res, err := client.Assets().SearchObjectsAQL(context.Background(), "objectTypeId = 132", &AssetsSearchOptions{
			PageSize:          1,
			FetchAll:          true,
			IncludeAttributes: true,
		})
		if err != nil {
			t.Fatalf("SearchObjectsAQL failed: %v", err)
		}
		if len(res.Values) != 3 || !res.IsLast || requests.Load() != 3 {
			t.Fatalf("unexpected result: values=%d isLast=%v requests=%d", len(res.Values), res.IsLast, requests.Load())
		}
		if len(res.ObjectTypeAttributes) != 3 ||
			res.ObjectTypeAttributes[0].ID != "10" ||
			res.ObjectTypeAttributes[1].ID != "20" ||
			res.ObjectTypeAttributes[2].ID != "30" {
			t.Fatalf("expected deduplicated ObjectTypeAttributes, got %+v", res.ObjectTypeAttributes)
		}
	})

	t.Run("clamps_negative_start_at_and_stops_on_empty_page", func(t *testing.T) {
		t.Parallel()

		var requests atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := requests.Add(1)
			if n == 1 && r.URL.Query().Get("startAt") != "0" {
				t.Errorf("expected clamped startAt=0, got %q", r.URL.Query().Get("startAt"))
				http.Error(w, "bad startAt", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if n == 1 {
				_, _ = w.Write([]byte(`{"startAt":0,"maxResults":1,"isLast":false,"values":[{"id":"1"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"startAt":1,"maxResults":1,"isLast":false,"values":[]}`))
		}))
		defer srv.Close()

		client, err := NewClient(
			WithBaseURL(srv.URL),
			WithCloudBaseURL(srv.URL),
			WithAssetsCloudID("cloud-7"),
			WithAssetsWorkspaceID("ws-7"),
			WithTransport(transport.New()),
		)
		if err != nil {
			t.Fatalf("new client: %v", err)
		}

		res, err := client.Assets().SearchObjectsAQL(context.Background(), "objectTypeId = 132", &AssetsSearchOptions{
			StartAt:  -5,
			PageSize: 1,
			FetchAll: true,
			MaxPages: 2,
		})
		if err != nil {
			t.Fatalf("SearchObjectsAQL failed: %v", err)
		}
		if res.StartAt != 0 || len(res.Values) != 1 || requests.Load() != 2 {
			t.Fatalf("unexpected result: startAt=%d values=%d requests=%d", res.StartAt, len(res.Values), requests.Load())
		}
	})

	t.Run("fetch_all_false_ignores_max_pages", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"startAt":0,"maxResults":1,"isLast":false,"values":[{"id":"1"}]}`))
		}))
		defer srv.Close()

		client, err := NewClient(
			WithBaseURL(srv.URL),
			WithCloudBaseURL(srv.URL),
			WithAssetsCloudID("cloud-7"),
			WithAssetsWorkspaceID("ws-7"),
			WithTransport(transport.New()),
		)
		if err != nil {
			t.Fatalf("new client: %v", err)
		}

		res, err := client.Assets().SearchObjectsAQL(context.Background(), "objectTypeId = 132", &AssetsSearchOptions{
			PageSize: 1,
			FetchAll: false,
			MaxPages: 1,
		})
		if err != nil || len(res.Values) != 1 {
			t.Fatalf("expected FetchAll=false to ignore MaxPages=1, got res=%+v err=%v", res, err)
		}
	})
}
