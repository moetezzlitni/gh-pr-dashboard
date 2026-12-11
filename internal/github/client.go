package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const apiBase = "https://api.github.com"

// Client talks to GitHub's REST API using a token obtained from gh CLI.
type Client struct {
	token      string
	httpClient *http.Client
	baseURL    string
}

// NewFromCLI uses the token already managed by GitHub CLI; it never prompts for credentials.
func NewFromCLI(ctx context.Context) (*Client, error) {
	cmd := exec.CommandContext(ctx, "gh", "auth", "token")
	output, err := cmd.Output()
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, errors.New("GitHub CLI (gh) is not installed; install it from https://cli.github.com/ and run `gh auth login`")
		}
		return nil, errors.New("GitHub CLI is not authenticated; run `gh auth login` and try again")
	}
	token := strings.TrimSpace(string(output))
	if token == "" {
		return nil, errors.New("GitHub CLI returned an empty token; run `gh auth login` and try again")
	}
	return &Client{token: token, httpClient: &http.Client{Timeout: 20 * time.Second}, baseURL: apiBase}, nil
}

func newClient(token string, httpClient *http.Client, baseURL string) *Client {
	return &Client{token: token, httpClient: httpClient, baseURL: strings.TrimRight(baseURL, "/")}
}

type SearchResult struct {
	Items []PullRequest `json:"items"`
}

type PullRequest struct {
	Number        int       `json:"number"`
	Title         string    `json:"title"`
	HTMLURL       string    `json:"html_url"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
	User          User      `json:"user"`
	Labels        []Label   `json:"labels"`
	RepositoryURL string    `json:"repository_url"`
	PullRequest   struct {
		URL string `json:"url"`
	} `json:"pull_request"`

	Repository string `json:"-"`
	CheckState string `json:"-"`
	HeadSHA    string `json:"-"`
}

type User struct {
	Login string `json:"login"`
}

type Label struct {
	Name string `json:"name"`
}

type pullRequestMeta struct {
	Head struct {
		SHA string `json:"sha"`
	} `json:"head"`
}

type checkRunList struct {
	CheckRuns []checkRun `json:"check_runs"`
}

type checkRun struct {
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
}

// Search returns open pull requests matching a GitHub search query.
func (c *Client) Search(ctx context.Context, query string) ([]PullRequest, error) {
	endpoint := "/search/issues?q=" + url.QueryEscape(query) + "&per_page=50&sort=updated&order=desc"
	var result SearchResult
	if err := c.getJSON(ctx, endpoint, &result); err != nil {
		return nil, err
	}
	for i := range result.Items {
		result.Items[i].Repository = repositoryName(result.Items[i].RepositoryURL)
		result.Items[i].CheckState = "unknown"
	}
	return result.Items, nil
}

// Enrich adds head SHAs and aggregate check states while limiting concurrent API requests.
func (c *Client) Enrich(ctx context.Context, prs []PullRequest) []PullRequest {
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for i := range prs {
		wg.Add(1)
		go func(pr *PullRequest) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			endpoint, err := c.pullRequestEndpoint(pr.PullRequest.URL)
			if err != nil {
				return
			}
			var meta pullRequestMeta
			if err := c.getJSON(ctx, endpoint, &meta); err != nil || meta.Head.SHA == "" {
				return
			}
			pr.HeadSHA = meta.Head.SHA
			var checks checkRunList
			path := fmt.Sprintf("/repos/%s/commits/%s/check-runs?per_page=100", pr.Repository, url.PathEscape(meta.Head.SHA))
			if err := c.getJSON(ctx, path, &checks); err != nil {
				return
			}
			pr.CheckState = DeriveCheckState(checks.CheckRuns)
		}(&prs[i])
	}
	wg.Wait()
	return prs
}

// DeriveCheckState collapses GitHub check runs into one display value.
func DeriveCheckState(checks []checkRun) string {
	if len(checks) == 0 {
		return "no checks"
	}
	running := false
	for _, check := range checks {
		if check.Status != "completed" {
			running = true
			continue
		}
		switch check.Conclusion {
		case "failure", "timed_out", "cancelled", "action_required", "startup_failure":
			return "failing"
		}
	}
	if running {
		return "running"
	}
	return "passing"
}

// pullRequestEndpoint validates that a pull request URL belongs to the configured API origin.
func (c *Client) pullRequestEndpoint(rawURL string) (string, error) {
	base, err := url.Parse(c.baseURL)
	if err != nil || !base.IsAbs() || base.Host == "" || base.User != nil {
		return "", errors.New("invalid configured GitHub API URL")
	}

	target, err := url.Parse(rawURL)
	if err != nil || !target.IsAbs() || target.Opaque != "" || target.Host == "" ||
		target.User != nil || target.Fragment != "" || target.RawQuery != "" ||
		!strings.EqualFold(target.Scheme, base.Scheme) ||
		!strings.EqualFold(target.Host, base.Host) ||
		!strings.HasPrefix(target.Path, "/repos/") ||
		!strings.Contains(target.Path, "/pulls/") {
		return "", errors.New("invalid pull request URL returned by GitHub")
	}

	return target.EscapedPath(), nil
}

// Diff fetches a pull request patch in GitHub's unified diff format.
func (c *Client) Diff(ctx context.Context, pr PullRequest) (string, error) {
	endpoint, err := c.pullRequestEndpoint(pr.PullRequest.URL)
	if err != nil {
		return "", err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+endpoint, nil)
	if err != nil {
		return "", err
	}
	c.setHeaders(request, "application/vnd.github.diff")
	response, err := c.httpClient.Do(request)
	if err != nil {
		return "", fmt.Errorf("fetch diff: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "", responseError(response)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 2<<20))
	if err != nil {
		return "", fmt.Errorf("read diff: %w", err)
	}
	return string(data), nil
}

// SubmitReview posts an approval, change request, or review comment.
func (c *Client) SubmitReview(ctx context.Context, pr PullRequest, event, body string) error {
	if event != "APPROVE" && event != "REQUEST_CHANGES" && event != "COMMENT" {
		return fmt.Errorf("unsupported review event %q", event)
	}
	if event != "APPROVE" && strings.TrimSpace(body) == "" {
		return errors.New("a review comment is required")
	}
	payload := struct {
		Event string `json:"event"`
		Body  string `json:"body,omitempty"`
	}{Event: event, Body: body}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode review: %w", err)
	}
	endpoint := fmt.Sprintf("/repos/%s/pulls/%d/reviews", pr.Repository, pr.Number)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+endpoint, bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	c.setHeaders(request, "application/vnd.github+json")
	response, err := c.httpClient.Do(request)
	if err != nil {
		return fmt.Errorf("submit review: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return responseError(response)
	}
	return nil
}

func (c *Client) getJSON(ctx context.Context, endpoint string, target any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+endpoint, nil)
	if err != nil {
		return err
	}
	c.setHeaders(request, "application/vnd.github+json")
	response, err := c.httpClient.Do(request)
	if err != nil {
		return fmt.Errorf("GitHub request failed: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return responseError(response)
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(target); err != nil {
		return fmt.Errorf("decode GitHub response: %w", err)
	}
	return nil
}

func (c *Client) setHeaders(request *http.Request, accept string) {
	request.Header.Set("Accept", accept)
	request.Header.Set("Authorization", "Bearer "+c.token)
	request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	request.Header.Set("User-Agent", "gh-pr-dashboard")
	if accept == "application/vnd.github+json" && request.Method != http.MethodGet {
		request.Header.Set("Content-Type", "application/json")
	}
}

func responseError(response *http.Response) error {
	message, _ := io.ReadAll(io.LimitReader(response.Body, 8<<10))
	text := strings.TrimSpace(string(message))
	if text == "" {
		text = http.StatusText(response.StatusCode)
	}
	return fmt.Errorf("GitHub API returned %s: %s", response.Status, text)
}

func repositoryName(repositoryURL string) string {
	const marker = "/repos/"
	if index := strings.Index(repositoryURL, marker); index >= 0 {
		return strings.Trim(repositoryURL[index+len(marker):], "/")
	}
	return ""
}
