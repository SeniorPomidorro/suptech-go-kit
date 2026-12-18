package slack

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const defaultListUsersFetchAllThrottle = time.Second

var userIDPattern = regexp.MustCompile(`^[UW][A-Z0-9]+$`)

// UsersService provides Slack users operations.
type UsersService struct {
	client *Client
}

// GetUserByID returns user by ID.
func (s *UsersService) GetUserByID(ctx context.Context, userID string) (*User, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, errors.New("slack: user ID is required")
	}

	params := url.Values{}
	params.Set("user", userID)

	req, err := s.client.newGetRequest(ctx, "users.info", params)
	if err != nil {
		return nil, err
	}

	var response struct {
		User User `json:"user"`
	}
	if err := s.client.do(req, &response); err != nil {
		return nil, err
	}
	if response.User.ID != userID {
		return nil, errors.New("slack: unexpected user ID")
	}
	return &response.User, nil
}

// GetUsersByID returns users for provided IDs.
func (s *UsersService) GetUsersByID(ctx context.Context, userIDs []string) ([]User, error) {
	if len(userIDs) == 0 {
		return nil, errors.New("slack: at least one user ID is required")
	}

	users := make([]User, 0, len(userIDs))
	for _, id := range userIDs {
		user, err := s.GetUserByID(ctx, id)
		if err != nil {
			return nil, err
		}
		users = append(users, *user)
	}
	return users, nil
}

// GetUsersByGroupID returns users belonging to a user group.
func (s *UsersService) GetUsersByGroupID(ctx context.Context, userGroupID string) ([]User, error) {
	ids, err := s.client.UserGroups().ListUserGroupUsers(ctx, &ListUserGroupUsersRequest{UserGroup: userGroupID})
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return []User{}, nil
	}
	return s.GetUsersByID(ctx, ids)
}

// GetUserByEmail returns a user and requires a valid user ID in the reply.
// Inactive users returned by Slack retain their Deleted flag. This is a form
// POST, so transports configured with WithRetryReadsOnly make one attempt.
func (s *UsersService) GetUserByEmail(ctx context.Context, email string) (*User, error) {
	if strings.TrimSpace(email) == "" {
		return nil, errors.New("slack: email is required")
	}

	// Keep email out of URLs and transport errors. Like Slack's Node SDK, use
	// a form POST even for reads: https://docs.slack.dev/apis/web-api/#basics
	req, err := s.client.newFormRequest(ctx, "users.lookupByEmail", url.Values{"email": {email}})
	if err != nil {
		return nil, err
	}

	var response struct {
		User User `json:"user"`
	}
	if err := s.client.do(req, &response); err != nil {
		return nil, err
	}
	if !userIDPattern.MatchString(response.User.ID) {
		return nil, errors.New("slack: invalid user ID in email lookup response")
	}
	return &response.User, nil
}

// ListUsers returns users from users.list and optionally fetches all pages.
func (s *UsersService) ListUsers(ctx context.Context, req *ListUsersRequest) (*ListUsersResponse, error) {
	if req == nil {
		req = &ListUsersRequest{}
	}

	teamID := strings.TrimSpace(req.TeamID)
	cursor := strings.TrimSpace(req.Cursor)
	combined := make([]User, 0)
	seenCursors := make(map[string]struct{})
	if cursor != "" && req.FetchAll {
		seenCursors[cursor] = struct{}{}
	}
	throttle := req.FetchAllThrottle
	if throttle <= 0 {
		throttle = defaultListUsersFetchAllThrottle
	}

	for {
		params := url.Values{}
		if cursor != "" {
			params.Set("cursor", cursor)
		}
		if req.IncludeLocale {
			params.Set("include_locale", "true")
		}
		if req.Limit > 0 {
			params.Set("limit", strconv.Itoa(req.Limit))
		}
		if teamID != "" {
			params.Set("team_id", teamID)
		} else {
			s.client.withTeamID(params)
		}

		httpReq, err := s.client.newGetRequest(ctx, "users.list", params)
		if err != nil {
			return nil, err
		}

		var response ListUsersResponse
		if err := s.client.do(httpReq, &response); err != nil {
			return nil, err
		}

		if response.Members == nil {
			return nil, errors.New("slack: missing users list")
		}
		if !req.FetchAll {
			return &response, nil
		}

		combined = append(combined, response.Members...)
		cursor = strings.TrimSpace(response.ResponseMetadata.NextCursor)
		if cursor == "" {
			response.Members = combined
			response.ResponseMetadata.NextCursor = ""
			return &response, nil
		}
		if _, exists := seenCursors[cursor]; exists {
			return nil, fmt.Errorf("slack: users.list returned repeated cursor %q", cursor)
		}
		seenCursors[cursor] = struct{}{}
		if err := sleepWithContext(ctx, throttle); err != nil {
			return nil, err
		}
	}
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
