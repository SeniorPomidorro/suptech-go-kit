package datadog

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// SlackChannel is a channel configured in the Datadog Slack integration.
type SlackChannel struct {
	Name    string              `json:"name"`
	Display SlackChannelDisplay `json:"display"`
}

// SlackChannelDisplay controls what appears in Slack notifications.
type SlackChannelDisplay struct {
	Message     bool `json:"message"`
	MuteButtons bool `json:"mute_buttons"`
	Notified    bool `json:"notified"`
	Snapshot    bool `json:"snapshot"`
	Tags        bool `json:"tags"`
}

// GetSlackChannel gets a configured Slack channel. The name includes the #
// prefix. An HTTP 404 is returned as a wrapped *transport.APIError.
func (c *Client) GetSlackChannel(ctx context.Context, account, name string) (*SlackChannel, error) {
	path, err := slackChannelsPath(account, name)
	if err != nil {
		return nil, fmt.Errorf("datadog: get Slack channel: %w", err)
	}
	var reply SlackChannel
	if err := c.doJSON(ctx, http.MethodGet, path+"/"+url.PathEscape(name), nil, nil, &reply); err != nil {
		return nil, fmt.Errorf("datadog: get Slack channel: %w", err)
	}
	if reply.Name != name {
		return nil, errors.New("datadog: get Slack channel: unexpected name in response")
	}
	return &reply, nil
}

// CreateSlackChannel adds a channel to a Datadog Slack integration account.
// The channel name includes the # prefix.
func (c *Client) CreateSlackChannel(ctx context.Context, account string, channel SlackChannel) (*SlackChannel, error) {
	path, err := slackChannelsPath(account, channel.Name)
	if err != nil {
		return nil, fmt.Errorf("datadog: create Slack channel: %w", err)
	}
	var reply SlackChannel
	if err := c.doJSON(ctx, http.MethodPost, path, nil, channel, &reply); err != nil {
		return nil, fmt.Errorf("datadog: create Slack channel: %w", err)
	}
	if reply.Name != channel.Name {
		return nil, errors.New("datadog: create Slack channel: unexpected name in response")
	}
	return &reply, nil
}

func slackChannelsPath(account, name string) (string, error) {
	if strings.TrimSpace(account) == "" || account == "." || account == ".." {
		return "", errors.New("invalid Slack account name")
	}
	channel, ok := strings.CutPrefix(name, "#")
	if !ok || strings.TrimSpace(channel) == "" {
		return "", errors.New("channel name must include the # prefix")
	}
	return "/api/v1/integration/slack/configuration/accounts/" + url.PathEscape(account) + "/channels", nil
}
