package slack

import (
	"errors"
	"fmt"
	"slices"
)

// Common Slack Web API error codes.
const (
	ErrCodeChannelNotFound  = "channel_not_found"
	ErrCodeNameTaken        = "name_taken"
	ErrCodeAlreadyInChannel = "already_in_channel"
	ErrCodeCantInviteSelf   = "cant_invite_self"
	ErrCodeIsArchived       = "is_archived"
	ErrCodeNotInChannel     = "not_in_channel"
)

// ErrChannelNotFound is returned when a channel cannot be found by ID or name.
var ErrChannelNotFound = errors.New("slack: channel not found")

// Error describes Slack API errors when JSON contains ok=false.
type Error struct {
	Code     string
	Needed   string
	Provided string
	Warning  string
}

// Error formats Slack API error details.
func (e *Error) Error() string {
	if e == nil {
		return "slack: api error"
	}
	if e.Code == "" {
		return "slack: api error"
	}
	return fmt.Sprintf("slack: api error code=%s", e.Code)
}

// Is supports errors.Is(err, ErrChannelNotFound) for Slack channel_not_found API errors.
func (e *Error) Is(target error) bool {
	return e != nil && target == ErrChannelNotFound && e.Code == ErrCodeChannelNotFound
}

// ErrorCode extracts the Slack API error code from err, or returns "" if err is not a *Error.
func ErrorCode(err error) string {
	var se *Error
	if !errors.As(err, &se) || se == nil {
		return ""
	}
	return se.Code
}

// IsErrorCode reports whether err wraps a Slack *Error with one of the given codes.
func IsErrorCode(err error, codes ...string) bool {
	code := ErrorCode(err)
	return code != "" && slices.Contains(codes, code)
}
