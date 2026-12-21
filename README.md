# suptech-go-kit

[![Test](https://github.com/SeniorPomidorro/suptech-go-kit/actions/workflows/test.yml/badge.svg)](https://github.com/SeniorPomidorro/suptech-go-kit/actions/workflows/test.yml)
[![Go Report Card](https://goreportcard.com/badge/github.com/SeniorPomidorro/suptech-go-kit)](https://goreportcard.com/report/github.com/SeniorPomidorro/suptech-go-kit)
[![GoDoc](https://godoc.org/github.com/SeniorPomidorro/suptech-go-kit?status.svg)](https://godoc.org/github.com/SeniorPomidorro/suptech-go-kit)

`suptech-go-kit` is a Go toolkit of API clients for common engineering integrations:

- Atlassian (Jira Issues/Users, Jira Assets, Jira Operations, Atlassian Teams)
- Slack (MVP + Iteration 2: Views, Canvas, Socket Mode)
- GitLab (raw file download)
- Datadog (teams and Slack integration channels)
- LLM (OpenAI-compatible chat completions)
- Shared HTTP transport with retry/timeout/error handling

The goal is to avoid rewriting the same integration plumbing for each API: auth, retries, pagination, error handling, and safe `context.Context` usage.

## What This Package Provides

- One shared `transport` layer for all clients
- Timeouts, retries for `429/5xx`, and `Retry-After` support
- Normalized HTTP errors via `transport.APIError`
- Slack `ok=false` responses mapped to `slack.Error`
- Cursor pagination in Slack `conversations.list`
- AQL search with `FetchAll` in Jira Assets
- Slack Socket Mode loop with automatic envelope ACK

## Installation

```bash
go get github.com/SeniorPomidorro/suptech-go-kit@latest
```

## Quick Start

### 1) Shared transport

```go
import (
	"time"

	"github.com/SeniorPomidorro/suptech-go-kit/pkg/transport"
)

tr := transport.New(
	transport.WithTimeout(10*time.Second),
	transport.WithRetry(transport.RetryConfig{MaxAttempts: 3}),
	transport.WithRetryReadsOnly(),
)
```

### 2) Jira/Atlassian client

```go
import (
	"context"

	"github.com/SeniorPomidorro/suptech-go-kit/pkg/apis/atlassian"
)

ctx := context.Background()

jira, err := atlassian.NewClient(
	atlassian.WithBaseURL("https://your-domain.atlassian.net"),
	atlassian.WithAuth(atlassian.Auth{
		Mode:  atlassian.AuthBasicEmailToken, // or AuthBearerToken / AuthBasicToken
		Email: "a@b.com",
		Token: "xxxx",
	}),
	atlassian.WithAssetsCloudID("cloud-id"),
	atlassian.WithAssetsWorkspaceID("workspace-id"),
	atlassian.WithOpsCloudID("cloud-id"),
	atlassian.WithTransport(tr),
)
if err != nil {
	panic(err)
}

issue, err := jira.Issues().GetIssue(ctx, "ABC-123")
if err != nil {
	panic(err)
}
_ = issue

// Create asset with structured types
payload := atlassian.NewCreateAssetObjectRequest(atlassian.AssetObjectInput{
	ObjectTypeID: "123",
	Attributes: []atlassian.AssetAttributeInput{
		{
			ObjectTypeAttributeID: "135",
			Values:                []string{"NY-1"},
		},
		{
			ObjectTypeAttributeID: "144",
			Values:                []string{"99"},
		},
	},
})

asset, err := jira.Assets().CreateObject(ctx, payload)
if err != nil {
	panic(err)
}
_ = asset
```

### 3) Slack client

```go
import (
	"context"

	"github.com/SeniorPomidorro/suptech-go-kit/pkg/apis/slack"
)

ctx := context.Background()

sl, err := slack.NewClient(
	slack.WithToken("xoxb-..."),
	slack.WithTeamID("T123"), // optional
	slack.WithTransport(tr),
)
if err != nil {
	panic(err)
}

msg, err := sl.Messages().PostMessage(ctx, &slack.PostMessageRequest{
	Channel: "C123",
	Text:    "hello",
})
if err != nil {
	panic(err)
}
_ = msg
```

### 4) GitLab client

```go
import (
	"context"

	"github.com/SeniorPomidorro/suptech-go-kit/pkg/apis/gitlab"
)

ctx := context.Background()

gl := gitlab.NewClient(
	gitlab.WithToken("glpat-..."),
	gitlab.WithTransport(tr),
)

raw, err := gl.DownloadRawFileByURL(ctx, "https://gitlab.com/group/project/-/raw/main/README.md")
if err != nil {
	panic(err)
}
_ = raw
```

## Package API Overview

### `pkg/transport`

- `transport.New(opts...)`
- `Do(req)`
- `DoJSON(req, out)`
- Options: `WithTimeout`, `WithRetry`, `WithRetryReadsOnly`, `WithLogger`, `WithBaseHeaders`
- `WithRetryReadsOnly()` limits retries to GET and HEAD, including when a write has a replayable body. The default Slack Web API and Datadog clients use this policy. When injecting a shared transport, configure its retry policy explicitly.

### `pkg/apis/atlassian`

- Issues: `CreateIssue`, `GetIssue`, `UpdateIssue`, `SaveStoryPoints`, `FindIssues` (`FetchAll`), `ManageTags`, `CreateComment`, `AddAttachment`, `DownloadAttachment`, `GetChangelog`, `GetTransitions`, `DoTransition`
- `Issues().DownloadAttachment(ctx, attachmentID)` downloads a Jira attachment by numeric ID. The default limit is `atlassian.MaxUploadBytes` (25 MiB). Pass a limit in MiB to override it, e.g. `Issues().DownloadAttachment(ctx, attachmentID, 10)`. Oversized files return `atlassian.ErrAttachmentTooLarge` and no partial data.
- ADF helpers: `TextToADF`, `ADFToText`
- Users: `FindUsers`, `BulkGetUsers`, `ListGroupMembers` (all active members of a group, every page)
- Assets: `SearchObjectsAQL` (`FetchAll`), `CreateObject`, `DeleteObject`, `UpdateObject`, `GetObject`
  - Structured request types: `CreateAssetObjectRequest`, `UpdateAssetObjectRequest`
  - Simplified factory functions: `NewCreateAssetObjectRequest`, `NewUpdateAssetObjectRequest`
- Operations: `CreateAlert`, `GetAlert`, `ListAlerts`, `CloseAlert` (the API accepts it with 202 and closes the alert asynchronously; it takes no close details, a note sent with the close is dropped; `Alert.AckTime` is when it was acknowledged), `EnableOpsForTeam`, `ListTeams`, `ListNotificationRules`, `ListSchedules`, `GetSchedule`, `ListOnCalls`, `GetTimeline`; `GetTeamMembers` and `SetTeamMemberRole` (a member's operations team role) call the undocumented Operations web gateway on the site, so they need the site `WithBaseURL` and an ops or assets cloud id
- Teams (Atlassian teams behind the Jira Team field, through the site gateway): `ListTeams`, `CreateTeam`, `LinkTeam` (sync members from a group), `RenameTeam`, `DeleteTeam`, each requiring the site id (the API needs it on some calls, though its spec calls it optional). `CreateTeam` is never retried, since a replayed create makes a second team

### `pkg/apis/slack`

- User groups: `CreateUserGroup`, `ListUserGroups`, `FindUserGroupByHandle` (active group, case-insensitive exact handle without `@`; `ErrUserGroupNotFound` or `ErrUserGroupAmbiguous`), `ListUserGroupUsers`, `UpdateUserGroupUsers`
- Conversations: `GetConversationList`, `CreateConversation`, `GetChannelByID`, `JoinConversation`, `InviteUserToChannel`, `InviteUsersToChannel`, `GetHistory`, `GetReplies`
  - `CreateConversation` sends a direct create without listing channels. Use `IsErrorCode(err, ErrCodeNameTaken)` for conflicts. Channel and user group creates are not replayed even with a custom retry policy.
  - `InviteUserToChannel(ctx, channelID, userID)` treats `already_in_channel` and `cant_invite_self` as no-ops for one user. `InviteUsersToChannel` preserves batch errors.
  - A missing or malformed response status is an error. An absent list of channels or user groups is not an empty list.
- Messages: `PostMessage`, `PostEphemeralMessage`, `UpdateMessage`
- Users: `GetUserByID`, `GetUsersByID`, `GetUsersByGroupID`, `GetUserByEmail`, `ListUsers` (`FetchAll`)
  - `GetUserByEmail` rejects malformed user IDs separately from Slack's `users_not_found` error.

- Views: `OpenView`, `UpdateView`
- Canvas: `CreateCanvas`, `ShareCanvas`
- Socket Mode runtime: `Run`, `RunWithHandler`

### `pkg/apis/gitlab`

- `DownloadRawFileByURL`

### `pkg/apis/datadog`

- Teams: `GetTeam` (by ID), `FindTeamByHandle` (exact match), `CreateTeam`. Both lookups return `ErrTeamNotFound` on absence; use `errors.Is` to check it.
- Slack integration: `GetSlackChannel`, `CreateSlackChannel` (use names such as `#alerts`). A lookup 404 matches `ErrSlackChannelNotFound` via `errors.Is` and preserves the underlying `*transport.APIError`.
- Configure `WithAPIKey`, `WithAppKey`, and optionally `WithBaseURL` for your Datadog site. Creates are not retried by default.

### `pkg/apis/llm`

- `CreateChatCompletion` for any OpenAI-compatible API, such as an LLM gateway. `ResponseFormat{Type: ResponseFormatJSONObject}` asks for a JSON answer; `Metadata` is passed through to the gateway.
- Configure `WithBaseURL` with the API root that precedes `/chat/completions` (for example `https://gateway.example.com/v1`) and `WithAPIKey` (sent as a bearer token).
- A completion is billed per call, so it is not retried by default. A non-2xx answer is a `*transport.APIError` with the status only, because the body can echo the prompt. A successful result has at least one choice.

## Update Issue & ADF Helpers

`UpdateIssue` is a general-purpose method for editing Jira issues. It supports both direct field values (`fields`) and update operations (`update`) as described in the [Jira REST API v3](https://docs.atlassian.com/jira/REST/cloud/#api/3/issue-editIssue).

Jira API v3 requires rich text fields (`description`, `environment`, and some custom fields) to be in [Atlassian Document Format (ADF)](https://developer.atlassian.com/cloud/jira/platform/apis/document/structure/). The package provides two helpers for basic text conversion:

- `TextToADF(text)` — converts text with inline formatting to ADF (`json.RawMessage`). Supports `*bold*`, `_italic_`, `+underline+`, `` `code` ``, and ` ``` ` code blocks.
- `ADFToText(adf)` — extracts text from ADF, restoring inline formatting markers. Inline cards render as their URL, linked text as `text (href)`; other unknown marks are ignored.

```go
// Update description with plain text converted to ADF
_, err := jira.Issues().UpdateIssue(ctx, "PROJ-123", &atlassian.UpdateIssueRequest{
    Fields: map[string]any{
        "summary":     "New title",                                       // plain string
        "description": atlassian.TextToADF("Line one\nLine two"),         // auto-converted to ADF
        "labels":      []string{"backend", "urgent"},                     // array of strings
        "assignee":    map[string]any{"accountId": "5b10a2844c20165700ab"},// object
    },
}, nil)

// Use update operations (add/remove/set)
_, err = jira.Issues().UpdateIssue(ctx, "PROJ-123", &atlassian.UpdateIssueRequest{
    Update: map[string][]any{
        "labels": {
            map[string]string{"add": "reviewed"},
            map[string]string{"remove": "needs-review"},
        },
    },
}, nil)

// Suppress email notifications and get updated issue back
notify := false
issue, err := jira.Issues().UpdateIssue(ctx, "PROJ-123", &atlassian.UpdateIssueRequest{
    Fields: map[string]any{"priority": map[string]any{"name": "High"}},
}, &atlassian.UpdateIssueOptions{
    NotifyUsers: &notify,
    ReturnIssue: true,
})

// Extract text from ADF (e.g. from issue.Fields)
text := atlassian.ADFToText(someADFBody)
```

> **Note:** `TextToADF` / `ADFToText` support basic inline formatting and code blocks. For advanced ADF features (tables, mentions, media), construct ADF manually as `json.RawMessage` and pass it directly into `fields`.

## Error Handling

HTTP-level API errors:

```go
import (
	"errors"
	"fmt"

	"github.com/SeniorPomidorro/suptech-go-kit/pkg/transport"
)

if err != nil {
	var apiErr *transport.APIError
	if errors.As(err, &apiErr) {
		fmt.Println(apiErr.StatusCode, apiErr.Body)
	}
}
```

Slack `ok=false` errors:

```go
import (
	"errors"
	"fmt"

	"github.com/SeniorPomidorro/suptech-go-kit/pkg/apis/slack"
)

if err != nil {
	var slackErr *slack.Error
	if errors.As(err, &slackErr) {
		fmt.Println(slackErr.Code) // e.g. channel_not_found
	}
}
```

## Socket Mode Example

```go
import (
	"context"
	"errors"

	"github.com/SeniorPomidorro/suptech-go-kit/pkg/apis/slack"
)

ctx := context.Background()

sm := slack.NewSocketModeClient(
	slack.WithAppLevelToken("xapp-..."),
	slack.WithSocketModeTransport(tr),
)

handler := slack.SocketModeHandlerFunc(func(ctx context.Context, event slack.SocketModeEvent) (*slack.SocketModeResponse, error) {
	return &slack.SocketModeResponse{
		Payload: map[string]any{"text": "processed"},
	}, nil
})

if err := sm.RunWithHandler(ctx, handler); err != nil && !errors.Is(err, context.Canceled) {
	panic(err)
}
```

## Principles

- Every public method accepts `context.Context`
- Secrets must never be logged
- API design and examples are production integration-oriented
