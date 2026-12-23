package atlassian

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/SeniorPomidorro/suptech-go-kit/pkg/transport"
)

const defaultMaxPages = 1000

// IssuesService provides Jira issue operations.
type IssuesService struct {
	client *Client
}

// FindIssuesOptions controls JQL search.
type FindIssuesOptions struct {
	Fields        []string
	Expand        []string
	PageSize      int
	NextPageToken string
	FetchAll      bool
	// MaxPages limits pages fetched when FetchAll is true (default 1000).
	MaxPages int
}

// CommentOption mutates comment creation payload.
type CommentOption func(payload map[string]any)

// WithCommentVisibility sets Jira comment visibility.
func WithCommentVisibility(visibilityType, value string) CommentOption {
	return func(payload map[string]any) {
		if strings.TrimSpace(visibilityType) == "" || strings.TrimSpace(value) == "" {
			return
		}
		payload["visibility"] = map[string]string{
			"type":  visibilityType,
			"value": value,
		}
	}
}

// WithCommentProperty appends arbitrary comment property.
func WithCommentProperty(key string, value any) CommentOption {
	return func(payload map[string]any) {
		if strings.TrimSpace(key) == "" {
			return
		}
		properties, _ := payload["properties"].([]map[string]any)
		properties = append(properties, map[string]any{
			"key":   key,
			"value": value,
		})
		payload["properties"] = properties
	}
}

// GetIssue returns Jira issue by key.
func (s *IssuesService) GetIssue(ctx context.Context, ticketKey string) (*Issue, error) {
	ticketKey = strings.TrimSpace(ticketKey)
	if ticketKey == "" {
		return nil, errors.New("atlassian: ticket key is required")
	}

	path := fmt.Sprintf("/rest/api/3/issue/%s", url.PathEscape(ticketKey))
	req, err := s.client.newRequest(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, err
	}

	var issue Issue
	if err := s.client.transport.DoJSON(req, &issue); err != nil {
		return nil, err
	}
	return &issue, nil
}

// CreateIssue creates a new Jira issue.
func (s *IssuesService) CreateIssue(ctx context.Context, body *CreateIssueRequest) (*CreatedIssue, error) {
	if body == nil {
		return nil, errors.New("atlassian: create request body is required")
	}

	req, err := s.client.newRequest(ctx, http.MethodPost, "/rest/api/3/issue", nil, body)
	if err != nil {
		return nil, err
	}

	var created CreatedIssue
	if err := s.client.transport.DoJSON(req, &created); err != nil {
		return nil, err
	}
	return &created, nil
}

// SaveStoryPoints updates Jira custom field for story points.
func (s *IssuesService) SaveStoryPoints(ctx context.Context, ticketKey string, points float64, fieldID string) error {
	ticketKey = strings.TrimSpace(ticketKey)
	if ticketKey == "" {
		return errors.New("atlassian: ticket key is required")
	}
	if strings.TrimSpace(fieldID) == "" {
		return errors.New("atlassian: field ID is required")
	}

	path := fmt.Sprintf("/rest/api/3/issue/%s", url.PathEscape(ticketKey))
	payload := map[string]any{
		"fields": map[string]any{
			fieldID: points,
		},
	}

	req, err := s.client.newRequest(ctx, http.MethodPut, path, nil, payload)
	if err != nil {
		return err
	}
	return s.client.doNoResponseBody(req)
}

// FindIssues executes JQL search and optionally fetches all pages.
func (s *IssuesService) FindIssues(ctx context.Context, jql string, opts *FindIssuesOptions) (*SearchResult, error) {
	if strings.TrimSpace(jql) == "" {
		return nil, errors.New("atlassian: jql is required")
	}

	if opts == nil {
		opts = &FindIssuesOptions{}
	}

	pageSize := opts.PageSize
	if pageSize <= 0 {
		pageSize = 100
	}

	fields := opts.Fields
	if len(fields) == 0 {
		fields = []string{"*all"}
	}

	maxPages := opts.MaxPages
	if maxPages <= 0 {
		maxPages = defaultMaxPages
	}

	nextPageToken := strings.TrimSpace(opts.NextPageToken)
	seenTokens := make(map[string]struct{})
	if nextPageToken != "" {
		seenTokens[nextPageToken] = struct{}{}
	}
	result := &SearchResult{}

	for pages := 1; ; pages++ {
		payload := map[string]any{
			"jql":        jql,
			"maxResults": pageSize,
			"fields":     fields,
		}
		if nextPageToken != "" {
			payload["nextPageToken"] = nextPageToken
		}
		if len(opts.Expand) > 0 {
			payload["expand"] = strings.Join(opts.Expand, ",")
		}

		req, err := s.client.newRequest(ctx, http.MethodPost, "/rest/api/3/search/jql", nil, payload)
		if err != nil {
			return nil, err
		}

		var page SearchResult
		if err := s.client.transport.DoJSON(req, &page); err != nil {
			return nil, err
		}

		if !opts.FetchAll {
			return &page, nil
		}

		result.Issues = append(result.Issues, page.Issues...)
		nextToken := strings.TrimSpace(page.NextPageToken)
		if page.IsLast || nextToken == "" {
			result.IsLast = true
			return result, nil
		}
		if _, seen := seenTokens[nextToken]; seen {
			return nil, fmt.Errorf("atlassian: issues search returned repeated nextPageToken %q", nextToken)
		}
		seenTokens[nextToken] = struct{}{}
		if pages >= maxPages {
			return nil, fmt.Errorf("atlassian: issues pagination exceeded max pages (%d)", maxPages)
		}
		nextPageToken = nextToken
	}
}

// UpdateIssue edits a Jira issue fields and/or applies update operations.
func (s *IssuesService) UpdateIssue(ctx context.Context, ticketKey string, body *UpdateIssueRequest, opts *UpdateIssueOptions) (*Issue, error) {
	ticketKey = strings.TrimSpace(ticketKey)
	if ticketKey == "" {
		return nil, errors.New("atlassian: ticket key is required")
	}
	if body == nil {
		return nil, errors.New("atlassian: update request body is required")
	}

	path := fmt.Sprintf("/rest/api/3/issue/%s", url.PathEscape(ticketKey))

	var query url.Values
	if opts != nil {
		query = url.Values{}
		if opts.NotifyUsers != nil && !*opts.NotifyUsers {
			query.Set("notifyUsers", "false")
		}
		if opts.OverrideScreenSecurity {
			query.Set("overrideScreenSecurity", "true")
		}
		if opts.OverrideEditableFlag {
			query.Set("overrideEditableFlag", "true")
		}
		if opts.ReturnIssue {
			query.Set("returnIssue", "true")
		}
		if opts.Expand != "" {
			query.Set("expand", opts.Expand)
		}
	}

	req, err := s.client.newRequest(ctx, http.MethodPut, path, query, body)
	if err != nil {
		return nil, err
	}

	if opts != nil && opts.ReturnIssue {
		var issue Issue
		if err := s.client.transport.DoJSON(req, &issue); err != nil {
			return nil, err
		}
		return &issue, nil
	}

	return nil, s.client.doNoResponseBody(req)
}

// GetChangelog returns the full change history of an issue, oldest first, across all pages.
func (s *IssuesService) GetChangelog(ctx context.Context, ticketKey string) ([]ChangelogEntry, error) {
	ticketKey = strings.TrimSpace(ticketKey)
	if ticketKey == "" {
		return nil, errors.New("atlassian: ticket key is required")
	}

	path := fmt.Sprintf("/rest/api/3/issue/%s/changelog", url.PathEscape(ticketKey))
	var entries []ChangelogEntry
	for pages := 1; ; pages++ {
		query := url.Values{}
		query.Set("startAt", strconv.Itoa(len(entries)))
		query.Set("maxResults", "100")

		req, err := s.client.newRequest(ctx, http.MethodGet, path, query, nil)
		if err != nil {
			return nil, err
		}

		var page changelogPage
		if err := s.client.transport.DoJSON(req, &page); err != nil {
			return nil, err
		}
		entries = append(entries, page.Values...)
		if page.IsLast || len(page.Values) == 0 {
			return entries, nil
		}
		if pages >= defaultMaxPages {
			return nil, fmt.Errorf("atlassian: changelog pagination exceeded max pages (%d)", defaultMaxPages)
		}
	}
}

// GetTransitions returns workflow transitions available on the issue.
func (s *IssuesService) GetTransitions(ctx context.Context, ticketKey string, opts *GetTransitionsOptions) (*TransitionsList, error) {
	ticketKey = strings.TrimSpace(ticketKey)
	if ticketKey == "" {
		return nil, errors.New("atlassian: ticket key is required")
	}

	var query url.Values
	if opts != nil {
		query = url.Values{}
		if opts.Expand != "" {
			query.Set("expand", opts.Expand)
		}
		if opts.TransitionID != "" {
			query.Set("transitionId", opts.TransitionID)
		}
		if opts.SkipRemoteOnlyCondition {
			query.Set("skipRemoteOnlyCondition", "true")
		}
		if opts.IncludeUnavailableTransitions {
			query.Set("includeUnavailableTransitions", "true")
		}
		if opts.SortByOpsBarAndStatus {
			query.Set("sortByOpsBarAndStatus", "true")
		}
	}

	path := fmt.Sprintf("/rest/api/3/issue/%s/transitions", url.PathEscape(ticketKey))
	req, err := s.client.newRequest(ctx, http.MethodGet, path, query, nil)
	if err != nil {
		return nil, err
	}

	var list TransitionsList
	if err := s.client.transport.DoJSON(req, &list); err != nil {
		return nil, err
	}
	return &list, nil
}

// DoTransition performs the requested workflow transition on the issue.
func (s *IssuesService) DoTransition(ctx context.Context, ticketKey string, body *DoTransitionRequest) error {
	ticketKey = strings.TrimSpace(ticketKey)
	if ticketKey == "" {
		return errors.New("atlassian: ticket key is required")
	}
	if body == nil {
		return errors.New("atlassian: transition request body is required")
	}
	if strings.TrimSpace(body.TransitionID) == "" {
		return errors.New("atlassian: transition id is required")
	}

	payload := map[string]any{
		"transition": map[string]string{"id": body.TransitionID},
	}
	if len(body.Fields) > 0 {
		payload["fields"] = body.Fields
	}
	if len(body.Update) > 0 {
		payload["update"] = body.Update
	}
	if len(body.Properties) > 0 {
		payload["properties"] = body.Properties
	}
	if len(body.HistoryMetadata) > 0 {
		payload["historyMetadata"] = body.HistoryMetadata
	}

	path := fmt.Sprintf("/rest/api/3/issue/%s/transitions", url.PathEscape(ticketKey))
	req, err := s.client.newRequest(ctx, http.MethodPost, path, nil, payload)
	if err != nil {
		return err
	}

	return s.client.doNoResponseBody(req)
}

// ManageTags updates Jira labels via add/remove or full replace.
func (s *IssuesService) ManageTags(ctx context.Context, ticketKey string, add, remove, replace []string) error {
	ticketKey = strings.TrimSpace(ticketKey)
	if ticketKey == "" {
		return errors.New("atlassian: ticket key is required")
	}

	payload := map[string]any{}
	if len(replace) > 0 {
		payload["fields"] = map[string]any{"labels": replace}
	} else {
		ops := make([]map[string]string, 0, len(add)+len(remove))
		for _, label := range add {
			if strings.TrimSpace(label) == "" {
				continue
			}
			ops = append(ops, map[string]string{"add": label})
		}
		for _, label := range remove {
			if strings.TrimSpace(label) == "" {
				continue
			}
			ops = append(ops, map[string]string{"remove": label})
		}
		if len(ops) == 0 {
			return nil
		}
		payload["update"] = map[string]any{"labels": ops}
	}

	path := fmt.Sprintf("/rest/api/3/issue/%s", url.PathEscape(ticketKey))
	req, err := s.client.newRequest(ctx, http.MethodPut, path, nil, payload)
	if err != nil {
		return err
	}
	return s.client.doNoResponseBody(req)
}

// CreateComment creates Jira comment from markup text; internal=true adds JSM internal property.
func (s *IssuesService) CreateComment(ctx context.Context, ticketKey, text string, internal bool, opts ...CommentOption) (*Comment, error) {
	ticketKey = strings.TrimSpace(ticketKey)
	if ticketKey == "" {
		return nil, errors.New("atlassian: ticket key is required")
	}
	if strings.TrimSpace(text) == "" {
		return nil, errors.New("atlassian: comment text is required")
	}
	return s.CreateCommentADF(ctx, ticketKey, TextToADF(text), internal, opts...)
}

// CreateCommentADF creates Jira comment using a pre-built ADF document; internal=true adds JSM internal property.
func (s *IssuesService) CreateCommentADF(ctx context.Context, ticketKey string, body json.RawMessage, internal bool, opts ...CommentOption) (*Comment, error) {
	ticketKey = strings.TrimSpace(ticketKey)
	if ticketKey == "" {
		return nil, errors.New("atlassian: ticket key is required")
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil, errors.New("atlassian: comment body is required")
	}
	if !json.Valid(trimmed) || trimmed[0] != '{' {
		return nil, errors.New("atlassian: comment body must be a valid JSON object")
	}

	payload := map[string]any{"body": json.RawMessage(trimmed)}
	if internal {
		payload["properties"] = []map[string]any{{
			"key":   "sd.public.comment",
			"value": map[string]any{"internal": true},
		}}
	}

	for _, opt := range opts {
		if opt != nil {
			opt(payload)
		}
	}

	path := fmt.Sprintf("/rest/api/3/issue/%s/comment", url.PathEscape(ticketKey))
	req, err := s.client.newRequest(ctx, http.MethodPost, path, nil, payload)
	if err != nil {
		return nil, err
	}

	var comment Comment
	if err := s.client.transport.DoJSON(req, &comment); err != nil {
		return nil, err
	}
	return &comment, nil
}

const bytesPerMiB = 1024 * 1024

// MaxUploadBytes is the default size limit for attachments downloaded for upload.
const MaxUploadBytes int64 = 25 * bytesPerMiB

// ErrAttachmentTooLarge means the file exceeds the caller's download limit.
var ErrAttachmentTooLarge = errors.New("atlassian: attachment exceeds download limit")

// DownloadAttachment downloads a Jira file by numeric ID up to MaxUploadBytes.
// Pass one positive limit in MiB to override the default.
func (s *IssuesService) DownloadAttachment(ctx context.Context, attachmentID string, maxMiB ...int64) ([]byte, error) {
	attachmentID = strings.TrimSpace(attachmentID)
	if id, err := strconv.ParseUint(attachmentID, 10, 64); err != nil || id == 0 {
		return nil, errors.New("atlassian: positive numeric attachment ID is required")
	}
	maxBytes := MaxUploadBytes
	if len(maxMiB) > 0 {
		if len(maxMiB) != 1 || maxMiB[0] <= 0 || maxMiB[0] > math.MaxInt64/bytesPerMiB {
			return nil, errors.New("atlassian: expected one positive attachment limit in MiB")
		}
		maxBytes = maxMiB[0] * bytesPerMiB
	}

	path := "/rest/api/3/attachment/content/" + attachmentID
	req, err := s.client.newRequest(ctx, http.MethodGet, path, url.Values{"redirect": {"false"}}, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "*/*")

	resp, err := s.client.transport.DoNoRedirect(req)
	if err != nil {
		return nil, fmt.Errorf("atlassian: download attachment: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		// Even an error response (e.g. 206) can contain private file bytes.
		return nil, &transport.APIError{StatusCode: resp.StatusCode, Status: resp.Status}
	}
	if resp.ContentLength > maxBytes {
		return nil, ErrAttachmentTooLarge
	}
	data, err := transport.ReadBodyLimited(resp.Body, maxBytes+1)
	if err != nil {
		return nil, fmt.Errorf("atlassian: read attachment: %w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, ErrAttachmentTooLarge
	}
	return data, nil
}

// AddAttachment uploads attachment to Jira issue.
func (s *IssuesService) AddAttachment(ctx context.Context, ticketKey, filename string, content []byte) (*Attachment, error) {
	ticketKey = strings.TrimSpace(ticketKey)
	if ticketKey == "" {
		return nil, errors.New("atlassian: ticket key is required")
	}
	if strings.TrimSpace(filename) == "" {
		return nil, errors.New("atlassian: filename is required")
	}

	var payload bytes.Buffer
	writer := multipart.NewWriter(&payload)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		return nil, fmt.Errorf("atlassian: create multipart file part: %w", err)
	}
	if _, err := part.Write(content); err != nil {
		return nil, fmt.Errorf("atlassian: write attachment content: %w", err)
	}
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("atlassian: close multipart writer: %w", err)
	}

	path := fmt.Sprintf("/rest/api/3/issue/%s/attachments", url.PathEscape(ticketKey))
	req, err := s.client.newRawRequest(ctx, http.MethodPost, path, nil, payload.Bytes(), writer.FormDataContentType())
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Atlassian-Token", "no-check")

	var attachments []Attachment
	if err := s.client.transport.DoJSON(req, &attachments); err != nil {
		return nil, err
	}
	if len(attachments) == 0 {
		return &Attachment{}, nil
	}
	return &attachments[0], nil
}

// MaxIssuePropertyBytes is Jira Cloud's maximum JSON value size for an issue property.
const MaxIssuePropertyBytes = 32768

func validateIssuePropertyKeys(ticketKey, propertyKey string) (string, string, error) {
	ticketKey = strings.TrimSpace(ticketKey)
	if ticketKey == "" {
		return "", "", errors.New("atlassian: ticket key is required")
	}
	if ticketKey == "." || ticketKey == ".." {
		return "", "", errors.New("atlassian: invalid ticket key")
	}
	propertyKey = strings.TrimSpace(propertyKey)
	if propertyKey == "" {
		return "", "", errors.New("atlassian: property key is required")
	}
	if propertyKey == "." || propertyKey == ".." {
		return "", "", errors.New("atlassian: invalid property key")
	}
	return ticketKey, propertyKey, nil
}

// GetIssueProperty returns one issue entity property by key.
// Missing properties return *transport.APIError with HTTP 404.
func (s *IssuesService) GetIssueProperty(ctx context.Context, ticketKey, propertyKey string) (*IssueProperty, error) {
	ticketKey, propertyKey, err := validateIssuePropertyKeys(ticketKey, propertyKey)
	if err != nil {
		return nil, err
	}

	path := fmt.Sprintf("/rest/api/3/issue/%s/properties/%s", url.PathEscape(ticketKey), url.PathEscape(propertyKey))
	req, err := s.client.newRequest(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, err
	}

	var prop IssueProperty
	if err := s.client.transport.DoJSON(req, &prop); err != nil {
		return nil, err
	}
	return &prop, nil
}

// SetIssueProperty creates or replaces an issue entity property with a JSON value
// up to MaxIssuePropertyBytes.
func (s *IssuesService) SetIssueProperty(ctx context.Context, ticketKey, propertyKey string, value any) error {
	ticketKey, propertyKey, err := validateIssuePropertyKeys(ticketKey, propertyKey)
	if err != nil {
		return err
	}
	if value == nil {
		return errors.New("atlassian: property value is required")
	}

	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("atlassian: marshal property value: %w", err)
	}
	trimmed := bytes.TrimSpace(encoded)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return errors.New("atlassian: property value must be a non-null JSON value")
	}
	if len(encoded) > MaxIssuePropertyBytes {
		return fmt.Errorf("atlassian: property value exceeds %d bytes", MaxIssuePropertyBytes)
	}

	path := fmt.Sprintf("/rest/api/3/issue/%s/properties/%s", url.PathEscape(ticketKey), url.PathEscape(propertyKey))
	req, err := s.client.newRawRequest(ctx, http.MethodPut, path, nil, encoded, "application/json")
	if err != nil {
		return err
	}

	return s.client.transport.DoJSON(req, nil)
}

// DeleteIssueProperty deletes an issue entity property by key.
// Missing properties return *transport.APIError with HTTP 404.
func (s *IssuesService) DeleteIssueProperty(ctx context.Context, ticketKey, propertyKey string) error {
	ticketKey, propertyKey, err := validateIssuePropertyKeys(ticketKey, propertyKey)
	if err != nil {
		return err
	}

	path := fmt.Sprintf("/rest/api/3/issue/%s/properties/%s", url.PathEscape(ticketKey), url.PathEscape(propertyKey))
	req, err := s.client.newRequest(ctx, http.MethodDelete, path, nil, nil)
	if err != nil {
		return err
	}

	return s.client.transport.DoJSON(req, nil)
}
