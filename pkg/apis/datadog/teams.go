package datadog

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/SeniorPomidorro/suptech-go-kit/pkg/transport"
)

const (
	teamsPath     = "/api/v2/team"
	teamType      = "team"
	teamsPageSize = 100
	maxTeamPages  = 1000
)

// ErrTeamNotFound reports a missing team by ID or exact handle.
var ErrTeamNotFound = errors.New("datadog: team not found")

// Team is a Datadog team.
type Team struct {
	ID     string
	Name   string
	Handle string
}

type teamAttributes struct {
	Name   string `json:"name"`
	Handle string `json:"handle"`
}

type teamResource struct {
	ID         string         `json:"id,omitempty"`
	Type       string         `json:"type"`
	Attributes teamAttributes `json:"attributes"`
}

func (r teamResource) team() (Team, error) {
	if r.Type != teamType || strings.TrimSpace(r.ID) == "" ||
		strings.TrimSpace(r.Attributes.Name) == "" || strings.TrimSpace(r.Attributes.Handle) == "" {
		return Team{}, errors.New("invalid team in response")
	}
	return Team{ID: r.ID, Name: r.Attributes.Name, Handle: r.Attributes.Handle}, nil
}

type teamsPage struct {
	Data  []teamResource `json:"data"`
	Links struct {
		Next string `json:"next"`
	} `json:"links"`
	Meta struct {
		Pagination struct {
			Total *int `json:"total"`
		} `json:"pagination"`
	} `json:"meta"`
}

type teamDocument struct {
	Data teamResource `json:"data"`
}

// GetTeam fetches a team by its immutable Datadog ID.
func (c *Client) GetTeam(ctx context.Context, id string) (*Team, error) {
	if strings.TrimSpace(id) == "" || id == "." || id == ".." {
		return nil, errors.New("datadog: team ID is required")
	}
	var reply teamDocument
	if err := c.doJSON(ctx, http.MethodGet, teamsPath+"/"+url.PathEscape(id), nil, nil, &reply); err != nil {
		var apiErr *transport.APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound {
			return nil, fmt.Errorf("%w: %w", ErrTeamNotFound, err)
		}
		return nil, fmt.Errorf("datadog: get team: %w", err)
	}
	team, err := reply.Data.team()
	if err != nil {
		return nil, fmt.Errorf("datadog: get team: %w", err)
	}
	if team.ID != id {
		return nil, errors.New("datadog: get team: unexpected ID in response")
	}
	return &team, nil
}

// FindTeamByHandle looks for an exact, case-sensitive handle. ErrTeamNotFound
// is returned only after all pages of valid search results have been exhausted.
func (c *Client) FindTeamByHandle(ctx context.Context, handle string) (*Team, error) {
	if strings.TrimSpace(handle) == "" {
		return nil, errors.New("datadog: team handle is required")
	}
	query := url.Values{
		"filter[keyword]": {handle},
		"page[size]":      {strconv.Itoa(teamsPageSize)},
	}
	seen := 0
	var lastID string
	for page := range maxTeamPages {
		query.Set("page[number]", strconv.Itoa(page))
		var reply teamsPage
		if err := c.doJSON(ctx, http.MethodGet, teamsPath, query, nil, &reply); err != nil {
			return nil, fmt.Errorf("datadog: find team: %w", err)
		}
		if reply.Data == nil {
			return nil, errors.New("datadog: find team: response has no data array")
		}
		for _, resource := range reply.Data {
			team, err := resource.team()
			if err != nil {
				return nil, fmt.Errorf("datadog: find team: %w", err)
			}
			if team.Handle == handle {
				return &team, nil
			}
		}

		// A repeated final page can otherwise appear to satisfy the advertised total.
		if len(reply.Data) > 0 {
			nextID := reply.Data[len(reply.Data)-1].ID
			if nextID == lastID {
				return nil, errors.New("datadog: find team: pagination did not advance")
			}
			lastID = nextID
		}
		seen += len(reply.Data)
		// The SDK uses zero-based page numbers and stops on a short page.
		// Honor optional pagination hints, but do not follow upstream URLs.
		more := len(reply.Data) >= teamsPageSize
		if total := reply.Meta.Pagination.Total; total != nil {
			if *total < seen {
				return nil, errors.New("datadog: find team: invalid pagination total")
			}
			more = *total > seen
		}
		if !more && reply.Links.Next == "" {
			if err := ctx.Err(); err != nil {
				return nil, fmt.Errorf("datadog: find team: %w", err)
			}
			return nil, ErrTeamNotFound
		}
		if len(reply.Data) == 0 {
			return nil, errors.New("datadog: find team: pagination did not advance")
		}
	}
	return nil, errors.New("datadog: find team: pagination limit exceeded")
}

// CreateTeam creates a Datadog team with the given name and handle.
func (c *Client) CreateTeam(ctx context.Context, name, handle string) (*Team, error) {
	if strings.TrimSpace(name) == "" || strings.TrimSpace(handle) == "" {
		return nil, errors.New("datadog: team name and handle are required")
	}
	request := teamDocument{Data: teamResource{
		Type:       teamType,
		Attributes: teamAttributes{Name: name, Handle: handle},
	}}
	var reply teamDocument
	if err := c.doJSON(ctx, http.MethodPost, teamsPath, nil, request, &reply); err != nil {
		return nil, fmt.Errorf("datadog: create team: %w", err)
	}
	team, err := reply.Data.team()
	if err != nil {
		return nil, fmt.Errorf("datadog: create team: %w", err)
	}
	if team.Handle != handle {
		return nil, errors.New("datadog: create team: unexpected handle in response")
	}
	return &team, nil
}
