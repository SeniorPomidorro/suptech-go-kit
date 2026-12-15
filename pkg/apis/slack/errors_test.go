package slack

import (
	"errors"
	"fmt"
	"testing"
)

func TestErrorCodeAndIsErrorCode(t *testing.T) {
	t.Parallel()

	apiErr := &Error{Code: ErrCodeNameTaken}
	wrapped := fmt.Errorf("create channel: %w", apiErr)

	if got := ErrorCode(apiErr); got != ErrCodeNameTaken {
		t.Fatalf("ErrorCode(apiErr) = %q, want %q", got, ErrCodeNameTaken)
	}
	if got := ErrorCode(wrapped); got != ErrCodeNameTaken {
		t.Fatalf("ErrorCode(wrapped) = %q, want %q", got, ErrCodeNameTaken)
	}
	if got := ErrorCode(errors.New("other")); got != "" {
		t.Fatalf("ErrorCode(other) = %q, want empty", got)
	}
	if got := ErrorCode(nil); got != "" {
		t.Fatalf("ErrorCode(nil) = %q, want empty", got)
	}

	if !IsErrorCode(wrapped, ErrCodeAlreadyInChannel, ErrCodeNameTaken) {
		t.Fatal("expected IsErrorCode to match wrapped error")
	}
	if IsErrorCode(wrapped, ErrCodeChannelNotFound) {
		t.Fatal("did not expect IsErrorCode to match unrelated code")
	}
	if IsErrorCode(&Error{}, "") {
		t.Fatal("empty error code must not match")
	}

	var nilErr *Error
	if got := ErrorCode(nilErr); got != "" {
		t.Fatalf("ErrorCode(nilErr) = %q, want empty", got)
	}
	if IsErrorCode(nilErr, ErrCodeNameTaken) {
		t.Fatal("IsErrorCode(nilErr) must be false")
	}
	wrappedNil := fmt.Errorf("wrap: %w", nilErr)
	if got := ErrorCode(wrappedNil); got != "" {
		t.Fatalf("ErrorCode(wrappedNil) = %q, want empty", got)
	}
	if IsErrorCode(wrappedNil, ErrCodeNameTaken) {
		t.Fatal("IsErrorCode(wrappedNil) must be false")
	}
}

func TestErrorIsChannelNotFound(t *testing.T) {
	t.Parallel()

	notFound := fmt.Errorf("lookup: %w", &Error{Code: ErrCodeChannelNotFound})
	if !errors.Is(notFound, ErrChannelNotFound) {
		t.Fatal("expected errors.Is(channel_not_found, ErrChannelNotFound) to be true")
	}
	if errors.Is(notFound, errors.New("unrelated")) {
		t.Fatal("did not expect channel_not_found to match unrelated error")
	}

	var nilErr *Error
	if errors.Is(nilErr, ErrChannelNotFound) {
		t.Fatal("did not expect typed-nil *Error to match ErrChannelNotFound")
	}

	other := fmt.Errorf("create: %w", &Error{Code: ErrCodeNameTaken})
	if errors.Is(other, ErrChannelNotFound) {
		t.Fatal("did not expect name_taken to match ErrChannelNotFound")
	}
}
