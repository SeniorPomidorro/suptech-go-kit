package slack

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// ConversationsService provides Slack conversation operations.
type ConversationsService struct {
	client *Client
}

const (
	// conversationListLimit is the largest page conversations.list accepts ("under 1000"); the default 100 burns the Tier 2 budget on big workspaces.
	conversationListLimit       = "999"
	defaultMaxConversationPages = 100
)

// GetConversationList follows cursors until the last page. Without a context
// deadline, scans are limited to 100 pages. Errors never return a partial list.
func (s *ConversationsService) GetConversationList(ctx context.Context, excludeArchived bool, channelTypes []string) ([]Conversation, error) {
	var all []Conversation
	err := s.walkConversationPages(ctx, excludeArchived, channelTypes, func(channels []Conversation) bool {
		all = append(all, channels...)
		return false
	})
	if err != nil {
		return nil, err
	}
	return all, nil
}

// FindConversationByName stops at the first exact match, using the same
// pagination limits as GetConversationList.
func (s *ConversationsService) FindConversationByName(ctx context.Context, name string, excludeArchived bool, channelTypes []string) (*Conversation, error) {
	target := strings.TrimSpace(name)
	if target == "" {
		return nil, errors.New("slack: conversation name is required")
	}

	var found *Conversation
	err := s.walkConversationPages(ctx, excludeArchived, channelTypes, func(channels []Conversation) bool {
		for i := range channels {
			if channels[i].Name == target {
				ch := channels[i]
				found = &ch
				return true
			}
		}
		return false
	})
	if err != nil {
		return nil, err
	}
	if found == nil {
		return nil, fmt.Errorf("%w: %s", ErrChannelNotFound, target)
	}
	return found, nil
}

func (s *ConversationsService) walkConversationPages(
	ctx context.Context,
	excludeArchived bool,
	channelTypes []string,
	visit func([]Conversation) bool,
) error {
	var cursor string
	seenCursors := make(map[string]struct{})
	_, hasDeadline := ctx.Deadline()

	for pages := 1; ; pages++ {
		channels, nextCursor, err := s.listConversationsPage(ctx, cursor, excludeArchived, channelTypes)
		if err != nil {
			return err
		}
		if visit(channels) {
			return nil
		}
		if nextCursor == "" {
			return nil
		}
		if _, seen := seenCursors[nextCursor]; seen {
			return fmt.Errorf("slack: conversations.list returned repeated cursor %q", nextCursor)
		}
		seenCursors[nextCursor] = struct{}{}
		// A caller-supplied deadline already bounds scans of large workspaces.
		if !hasDeadline && pages >= defaultMaxConversationPages {
			return fmt.Errorf("slack: conversations pagination exceeded max pages (%d)", defaultMaxConversationPages)
		}
		cursor = nextCursor
	}
}

func (s *ConversationsService) listConversationsPage(ctx context.Context, cursor string, excludeArchived bool, channelTypes []string) ([]Conversation, string, error) {
	params := url.Values{}
	params.Set("limit", conversationListLimit)
	if excludeArchived {
		params.Set("exclude_archived", "true")
	}
	if len(channelTypes) > 0 {
		params.Set("types", strings.Join(channelTypes, ","))
	}
	if cursor != "" {
		params.Set("cursor", cursor)
	}
	s.client.withTeamID(params)

	req, err := s.client.newGetRequest(ctx, "conversations.list", params)
	if err != nil {
		return nil, "", err
	}

	var response struct {
		Channels         []Conversation   `json:"channels"`
		ResponseMetadata ResponseMetadata `json:"response_metadata"`
	}
	if err := s.client.do(req, &response); err != nil {
		return nil, "", err
	}
	if response.Channels == nil {
		return nil, "", errors.New("slack: missing conversations list")
	}
	for i := range response.Channels {
		if strings.TrimSpace(response.Channels[i].ID) == "" {
			return nil, "", errors.New("slack: missing conversation ID")
		}
	}
	return response.Channels, strings.TrimSpace(response.ResponseMetadata.NextCursor), nil
}

// CreateConversation creates a Slack channel directly. A taken name returns
// ErrCodeNameTaken; the operation never lists or adopts existing channels.
func (s *ConversationsService) CreateConversation(ctx context.Context, name string, isPrivate bool) (*Conversation, error) {
	if strings.TrimSpace(name) == "" {
		return nil, errors.New("slack: conversation name is required")
	}

	form := url.Values{}
	form.Set("name", name)
	if isPrivate {
		form.Set("is_private", "true")
	}
	s.client.withTeamID(form)

	req, err := s.client.newFormRequest(ctx, "conversations.create", form)
	if err != nil {
		return nil, err
	}
	// A server failure may arrive after Slack created the channel.
	req.GetBody = nil
	return s.channelResponse(req, "")
}

func (s *ConversationsService) channelResponse(req *http.Request, expectedID string) (*Conversation, error) {
	var response struct {
		Channel Conversation `json:"channel"`
	}
	if err := s.client.do(req, &response); err != nil {
		return nil, err
	}
	if strings.TrimSpace(response.Channel.ID) == "" || (expectedID != "" && response.Channel.ID != expectedID) {
		return nil, errors.New("slack: missing or unexpected conversation ID")
	}
	if expectedID == "" && strings.TrimSpace(response.Channel.Name) == "" {
		return nil, errors.New("slack: missing created conversation name")
	}
	return &response.Channel, nil
}

// GetChannelByID returns conversation by channel ID.
func (s *ConversationsService) GetChannelByID(ctx context.Context, channelID string) (*Conversation, error) {
	if strings.TrimSpace(channelID) == "" {
		return nil, errors.New("slack: channel ID is required")
	}

	params := url.Values{}
	params.Set("channel", channelID)

	req, err := s.client.newGetRequest(ctx, "conversations.info", params)
	if err != nil {
		return nil, err
	}

	return s.channelResponse(req, channelID)
}

// GetHistory fetches message history from a conversation.
// Uses conversations.history Slack API method.
func (s *ConversationsService) GetHistory(ctx context.Context, req *GetHistoryRequest) (*HistoryResponse, error) {
	if req == nil {
		return nil, errors.New("slack: request is required")
	}
	if strings.TrimSpace(req.Channel) == "" {
		return nil, errors.New("slack: channel ID is required")
	}

	params := url.Values{}
	params.Set("channel", req.Channel)
	if req.Cursor != "" {
		params.Set("cursor", req.Cursor)
	}
	if req.IncludeAllMetadata {
		params.Set("include_all_metadata", "true")
	}
	if req.Inclusive {
		params.Set("inclusive", "true")
	}
	if req.Latest != "" {
		params.Set("latest", req.Latest)
	}
	if req.Oldest != "" {
		params.Set("oldest", req.Oldest)
	}
	if req.Limit > 0 {
		params.Set("limit", strconv.Itoa(req.Limit))
	}

	httpReq, err := s.client.newGetRequest(ctx, "conversations.history", params)
	if err != nil {
		return nil, err
	}

	var response HistoryResponse
	if err := s.client.do(httpReq, &response); err != nil {
		return nil, err
	}
	return &response, nil
}

// GetReplies fetches replies (thread messages) for a given parent message.
// Uses conversations.replies Slack API method.
func (s *ConversationsService) GetReplies(ctx context.Context, req *GetRepliesRequest) (*HistoryResponse, error) {
	if req == nil {
		return nil, errors.New("slack: request is required")
	}
	if strings.TrimSpace(req.Channel) == "" {
		return nil, errors.New("slack: channel ID is required")
	}
	if strings.TrimSpace(req.TS) == "" {
		return nil, errors.New("slack: thread timestamp is required")
	}

	params := url.Values{}
	params.Set("channel", req.Channel)
	params.Set("ts", req.TS)
	if req.Cursor != "" {
		params.Set("cursor", req.Cursor)
	}
	if req.IncludeAllMetadata {
		params.Set("include_all_metadata", "true")
	}
	if req.Inclusive {
		params.Set("inclusive", "true")
	}
	if req.Latest != "" {
		params.Set("latest", req.Latest)
	}
	if req.Oldest != "" {
		params.Set("oldest", req.Oldest)
	}
	if req.Limit > 0 {
		params.Set("limit", strconv.Itoa(req.Limit))
	}

	httpReq, err := s.client.newGetRequest(ctx, "conversations.replies", params)
	if err != nil {
		return nil, err
	}

	var response HistoryResponse
	if err := s.client.do(httpReq, &response); err != nil {
		return nil, err
	}
	return &response, nil
}

// JoinConversation joins the bot to a public channel; requires the channels:join scope.
func (s *ConversationsService) JoinConversation(ctx context.Context, channelID string) (*Conversation, error) {
	if strings.TrimSpace(channelID) == "" {
		return nil, errors.New("slack: channel ID is required")
	}

	form := url.Values{}
	form.Set("channel", channelID)
	s.client.withTeamID(form)

	req, err := s.client.newFormRequest(ctx, "conversations.join", form)
	if err != nil {
		return nil, err
	}

	return s.channelResponse(req, channelID)
}

// InviteUserToChannel invites one user. Inviting an existing member or the
// caller itself is a no-op. A batch rejection must not mask other users' failures.
func (s *ConversationsService) InviteUserToChannel(ctx context.Context, channelID, userID string) error {
	if userID == "" || strings.ContainsAny(userID, ", \t\r\n") {
		return errors.New("slack: a single user ID is required")
	}
	_, err := s.InviteUsersToChannel(ctx, []string{userID}, channelID)
	if IsErrorCode(err, ErrCodeAlreadyInChannel, ErrCodeCantInviteSelf) {
		return nil
	}
	return err
}

// InviteUsersToChannel invites users to a channel.
func (s *ConversationsService) InviteUsersToChannel(ctx context.Context, userIDs []string, channelID string) (*Conversation, error) {
	if strings.TrimSpace(channelID) == "" {
		return nil, errors.New("slack: channel ID is required")
	}
	if len(userIDs) == 0 {
		return nil, errors.New("slack: at least one user ID is required")
	}

	form := url.Values{}
	form.Set("channel", channelID)
	form.Set("users", strings.Join(userIDs, ","))
	s.client.withTeamID(form)

	req, err := s.client.newFormRequest(ctx, "conversations.invite", form)
	if err != nil {
		return nil, err
	}

	return s.channelResponse(req, channelID)
}
