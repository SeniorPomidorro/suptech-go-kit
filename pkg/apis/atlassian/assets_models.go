package atlassian

import "slices"

// ConnectedTicket is a Jira issue that references an Assets object through an Assets field.
type ConnectedTicket struct {
	ID  string `json:"id"`
	Key string `json:"key"`
}

// AssetsSearchOptions controls AQL pagination and response shape.
type AssetsSearchOptions struct {
	StartAt           int
	PageSize          int
	FetchAll          bool
	IncludeAttributes bool
	// MaxPages limits pages fetched when FetchAll is true (default 1000).
	MaxPages int
}

// AssetsSearchResult is a paginated Assets AQL response.
type AssetsSearchResult struct {
	StartAt              int                   `json:"startAt"`
	MaxResults           int                   `json:"maxResults"`
	Total                int                   `json:"total"`
	IsLast               bool                  `json:"isLast"`
	Values               []AssetObject         `json:"values,omitempty"`
	ObjectTypeAttributes []ObjectTypeAttribute `json:"objectTypeAttributes,omitempty"`
}

// AssetObject is a Jira Assets object DTO.
type AssetObject struct {
	ID         string            `json:"id"`
	ObjectKey  string            `json:"objectKey,omitempty"`
	Label      string            `json:"label,omitempty"`
	ObjectType AssetObjectType   `json:"objectType,omitempty"`
	Attributes []AssetObjectAttr `json:"attributes,omitempty"`
	Avatar     map[string]any    `json:"avatar,omitempty"`
	Created    string            `json:"created,omitempty"`
	Updated    string            `json:"updated,omitempty"`
}

// AssetObjectType is a minimal object type descriptor.
type AssetObjectType struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

// AssetObjectAttr is a minimal object attribute descriptor.
type AssetObjectAttr struct {
	WorkspaceID           string                  `json:"workspaceId,omitempty"`
	GlobalID              string                  `json:"globalId,omitempty"`
	ID                    string                  `json:"id,omitempty"`
	ObjectTypeAttributeID string                  `json:"objectTypeAttributeId,omitempty"`
	ObjectAttributeValues []AssetAttributeValue   `json:"objectAttributeValues,omitempty"`
	ObjectID              string                  `json:"objectId,omitempty"`
}

// AssetAttributeValue represents a single value within an object attribute.
type AssetAttributeValue struct {
	DisplayValue     string                 `json:"displayValue,omitempty"`
	SearchValue      string                 `json:"searchValue,omitempty"`
	Value            string                 `json:"value,omitempty"`
	ReferencedType   bool                   `json:"referencedType,omitempty"`
	User             *AssetAttributeUser    `json:"user,omitempty"`
	Group            *AssetAttributeGroup   `json:"group,omitempty"`
	ReferencedObject *AssetReferencedObject `json:"referencedObject,omitempty"`
}

// AssetAttributeUser represents a user value in an attribute.
type AssetAttributeUser struct {
	AvatarURL    string `json:"avatarUrl,omitempty"`
	DisplayName  string `json:"displayName,omitempty"`
	Name         string `json:"name,omitempty"`
	Key          string `json:"key,omitempty"`
	EmailAddress string `json:"emailAddress,omitempty"`
	IsDeleted    bool   `json:"isDeleted,omitempty"`
}

// AssetAttributeGroup represents a group value in an attribute.
type AssetAttributeGroup struct {
	AvatarURL string `json:"avatarUrl,omitempty"`
	Name      string `json:"name,omitempty"`
}

// AssetReferencedObject represents a referenced asset object in an attribute.
type AssetReferencedObject struct {
	ID         string           `json:"id,omitempty"`
	ObjectKey  string           `json:"objectKey,omitempty"`
	Label      string           `json:"label,omitempty"`
	ObjectType *AssetObjectType `json:"objectType,omitempty"`
}

// ObjectSchema represents a Jira Assets object schema.
type ObjectSchema struct {
	WorkspaceID     string `json:"workspaceId,omitempty"`
	GlobalID        string `json:"globalId,omitempty"`
	ID              string `json:"id"`
	Name            string `json:"name"`
	ObjectSchemaKey string `json:"objectSchemaKey"`
	Status          string `json:"status,omitempty"`
	Description     string `json:"description,omitempty"`
	Created         string `json:"created,omitempty"`
	Updated         string `json:"updated,omitempty"`
	ObjectCount     int    `json:"objectCount,omitempty"`
	ObjectTypeCount int    `json:"objectTypeCount,omitempty"`
}

// ObjectTypeEntry represents a single object type within a schema.
type ObjectTypeEntry struct {
	WorkspaceID        string `json:"workspaceId,omitempty"`
	GlobalID           string `json:"globalId,omitempty"`
	ID                 string `json:"id"`
	Name               string `json:"name"`
	Description        string `json:"description,omitempty"`
	IconID             string `json:"iconId,omitempty"`
	Position           int    `json:"position"`
	ObjectCount        int    `json:"objectCount"`
	ObjectSchemaID     string `json:"objectSchemaId,omitempty"`
	Inherited          bool   `json:"inherited"`
	AbstractObjectType bool   `json:"abstractObjectType"`
	ParentObjectTypeID string `json:"parentObjectTypeId,omitempty"`
}

// ObjectSchemaList represents a paginated list of object schemas.
type ObjectSchemaList struct {
	Values []ObjectSchema `json:"values"`
}

func (r *AssetsSearchResult) findObject(match func(*AssetObject) bool) *AssetObject {
	if r == nil {
		return nil
	}
	for i := range r.Values {
		if match(&r.Values[i]) {
			return &r.Values[i]
		}
	}
	return nil
}

// FindObjectByID returns an object by its ID.
func (r *AssetsSearchResult) FindObjectByID(id string) *AssetObject {
	return r.findObject(func(o *AssetObject) bool { return o.ID == id })
}

// FindObjectByKey returns an object by its ObjectKey.
func (r *AssetsSearchResult) FindObjectByKey(key string) *AssetObject {
	return r.findObject(func(o *AssetObject) bool { return o.ObjectKey == key })
}

// FindObjectByLabel returns an object by its Label.
func (r *AssetsSearchResult) FindObjectByLabel(label string) *AssetObject {
	return r.findObject(func(o *AssetObject) bool { return o.Label == label })
}

// GetAttributeByID returns an attribute by its ObjectTypeAttributeID.
func (o *AssetObject) GetAttributeByID(attributeID string) *AssetObjectAttr {
	if o == nil {
		return nil
	}
	for i := range o.Attributes {
		if o.Attributes[i].ObjectTypeAttributeID == attributeID {
			return &o.Attributes[i]
		}
	}
	return nil
}

// GetAttributeValues returns all values of an attribute by its ObjectTypeAttributeID.
func (o *AssetObject) GetAttributeValues(attributeID string) []AssetAttributeValue {
	attr := o.GetAttributeByID(attributeID)
	if attr == nil {
		return nil
	}
	return attr.ObjectAttributeValues
}

// GetAttributeValue returns the first Value string of an attribute.
// Returns empty string if the attribute is missing or has no values.
// Note: user/group/reference attributes do not populate Value;
// use GetAttributeDisplayValue for those types.
func (o *AssetObject) GetAttributeValue(attributeID string) string {
	values := o.GetAttributeValues(attributeID)
	if len(values) == 0 {
		return ""
	}
	return values[0].Value
}

// GetAttributeDisplayValue returns the first DisplayValue string of an attribute.
// Returns empty string if the attribute is missing or has no values.
func (o *AssetObject) GetAttributeDisplayValue(attributeID string) string {
	values := o.GetAttributeValues(attributeID)
	if len(values) == 0 {
		return ""
	}
	return values[0].DisplayValue
}

// GetAttributeStringValues returns all non-empty Value strings of an attribute.
func (o *AssetObject) GetAttributeStringValues(attributeID string) []string {
	values := o.GetAttributeValues(attributeID)
	var out []string
	for _, v := range values {
		if v.Value != "" {
			out = append(out, v.Value)
		}
	}
	return out
}

// GetAttributeReferencedIDs returns all non-empty ReferencedObject.ID strings of an attribute.
func (o *AssetObject) GetAttributeReferencedIDs(attributeID string) []string {
	values := o.GetAttributeValues(attributeID)
	var out []string
	for _, v := range values {
		if v.ReferencedObject != nil && v.ReferencedObject.ID != "" {
			out = append(out, v.ReferencedObject.ID)
		}
	}
	return out
}

// GetAttributeActiveUsers returns all non-deleted users stored in an attribute.
func (o *AssetObject) GetAttributeActiveUsers(attributeID string) []AssetAttributeUser {
	values := o.GetAttributeValues(attributeID)
	var out []AssetAttributeUser
	for _, v := range values {
		if v.User != nil && !v.User.IsDeleted {
			out = append(out, *v.User)
		}
	}
	return out
}

// CreateAssetObjectRequest represents the payload for creating an asset object.
type CreateAssetObjectRequest struct {
	ObjectTypeID string                        `json:"objectTypeId"`
	Attributes   []CreateAssetObjectAttribute  `json:"attributes"`
}

// CreateAssetObjectAttribute represents a single attribute in the create request.
type CreateAssetObjectAttribute struct {
	ObjectTypeAttributeID string                      `json:"objectTypeAttributeId"`
	ObjectAttributeValues []CreateAssetAttributeValue `json:"objectAttributeValues"`
}

// CreateAssetAttributeValue represents a single value in the create request.
type CreateAssetAttributeValue struct {
	Value string `json:"value"`
}

// UpdateAssetObjectRequest represents the payload for updating an asset object.
type UpdateAssetObjectRequest struct {
	ObjectTypeID string                        `json:"objectTypeId,omitempty"`
	Attributes   []CreateAssetObjectAttribute  `json:"attributes,omitempty"`
}

// AssetObjectInput is a simplified input for building CreateAssetObjectRequest or UpdateAssetObjectRequest.
type AssetObjectInput struct {
	ObjectTypeID string
	Attributes   []AssetAttributeInput
}

// AssetAttributeInput is a simplified attribute input with string slice values.
type AssetAttributeInput struct {
	ObjectTypeAttributeID string
	Values                []string
}

// NewCreateAssetObjectRequest builds a CreateAssetObjectRequest from simplified input.
func NewCreateAssetObjectRequest(input AssetObjectInput) *CreateAssetObjectRequest {
	return &CreateAssetObjectRequest{
		ObjectTypeID: input.ObjectTypeID,
		Attributes:   buildCreateAssetObjectAttributes(input.Attributes),
	}
}

// AssetAttributesFromMap converts an attribute-ID-to-values map into a deterministically
// sorted slice of AssetAttributeInput.
func AssetAttributesFromMap(attrs map[string][]string) []AssetAttributeInput {
	if len(attrs) == 0 {
		return nil
	}
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	out := make([]AssetAttributeInput, 0, len(keys))
	for _, k := range keys {
		out = append(out, AssetAttributeInput{
			ObjectTypeAttributeID: k,
			Values:                slices.Clone(attrs[k]),
		})
	}
	return out
}

func buildCreateAssetObjectAttributes(attrs []AssetAttributeInput) []CreateAssetObjectAttribute {
	out := make([]CreateAssetObjectAttribute, 0, len(attrs))
	for _, attr := range attrs {
		values := make([]CreateAssetAttributeValue, 0, len(attr.Values))
		for _, v := range attr.Values {
			values = append(values, CreateAssetAttributeValue{Value: v})
		}
		out = append(out, CreateAssetObjectAttribute{
			ObjectTypeAttributeID: attr.ObjectTypeAttributeID,
			ObjectAttributeValues: values,
		})
	}
	return out
}

// ObjectTypeAttribute represents an attribute definition for an object type.
type ObjectTypeAttribute struct {
	WorkspaceID             string         `json:"workspaceId,omitempty"`
	GlobalID                string         `json:"globalId,omitempty"`
	ID                      string         `json:"id"`
	Name                    string         `json:"name"`
	Label                   bool           `json:"label"`
	Description             string         `json:"description,omitempty"`
	Type                    int            `json:"type"`
	DefaultType             *AttributeType `json:"defaultType,omitempty"`
	Editable                bool           `json:"editable"`
	System                  bool           `json:"system"`
	Sortable                bool           `json:"sortable"`
	Summable                bool           `json:"summable"`
	Indexed                 bool           `json:"indexed"`
	MinimumCardinality      int            `json:"minimumCardinality"`
	MaximumCardinality      int            `json:"maximumCardinality"`
	Removable               bool           `json:"removable"`
	Hidden                  bool           `json:"hidden"`
	IncludeChildObjectTypes bool           `json:"includeChildObjectTypes"`
	UniqueAttribute         bool           `json:"uniqueAttribute"`
	Options                 string         `json:"options,omitempty"`
	Position                int            `json:"position"`
	ReferenceObjectTypeID   string         `json:"referenceObjectTypeId,omitempty"`
	ReferenceType           *ReferenceType `json:"referenceType,omitempty"`
}

// AttributeType represents the default sub-type of an attribute (for Type=0).
type AttributeType struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// ReferenceType represents the reference type metadata of an object-reference attribute.
type ReferenceType struct {
	WorkspaceID string `json:"workspaceId,omitempty"`
	GlobalID    string `json:"globalId,omitempty"`
	Name        string `json:"name"`
}

// NewUpdateAssetObjectRequest builds an UpdateAssetObjectRequest from simplified input.
func NewUpdateAssetObjectRequest(input AssetObjectInput) *UpdateAssetObjectRequest {
	return &UpdateAssetObjectRequest{
		ObjectTypeID: input.ObjectTypeID,
		Attributes:   buildCreateAssetObjectAttributes(input.Attributes),
	}
}
