package github

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestDeriveCheckState(t *testing.T) {
	tests := []struct {
		name   string
		checks []checkRun
		want   string
	}{
		{name: "no checks", want: "no checks"},
		{name: "passing", checks: []checkRun{{Status: "completed", Conclusion: "success"}}, want: "passing"},
		{name: "pending", checks: []checkRun{{Status: "in_progress"}}, want: "running"},
		{name: "failure wins over pending", checks: []checkRun{{Status: "completed", Conclusion: "failure"}, {Status: "queued"}}, want: "failing"},
		{name: "skipped counts as complete", checks: []checkRun{{Status: "completed", Conclusion: "skipped"}}, want: "passing"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := DeriveCheckState(test.checks); got != test.want {
				t.Fatalf("DeriveCheckState() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestSearchParsesRepositoryAndURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("unexpected request: method=%s authorization=%q", request.Method, request.Header.Get("Authorization"))
		}
		if got := request.URL.Query().Get("q"); got != "is:pr is:open author:@me" {
			t.Errorf("query = %q", got)
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"items":[{"number":7,"title":"Improve startup","html_url":"https://github.com/acme/app/pull/7","repository_url":"https://api.github.com/repos/acme/app","pull_request":{"url":"https://api.github.com/repos/acme/app/pulls/7"}}]}`))
	}))
	defer server.Close()

	client := newClient("test-token", server.Client(), server.URL)
	prs, err := client.Search(context.Background(), "is:pr is:open author:@me")
	if err != nil {
		t.Fatal(err)
	}
	if len(prs) != 1 || prs[0].Repository != "acme/app" || prs[0].Number != 7 {
		t.Fatalf("unexpected pull request result: %#v", prs)
	}
	if !strings.Contains(prs[0].PullRequest.URL, "/pulls/7") {
		t.Fatalf("pull request URL not parsed: %q", prs[0].PullRequest.URL)
	}
}

func TestSubmitReviewRequiresBodyForComments(t *testing.T) {
	client := newClient("test-token", http.DefaultClient, "https://api.github.com")
	if err := client.SubmitReview(context.Background(), PullRequest{Repository: "acme/app", Number: 3}, "COMMENT", " "); err == nil {
		t.Fatal("expected empty review comment to be rejected")
	}
}

func TestRepositoryName(t *testing.T) {
	got := repositoryName("https://api.github.com/repos/acme/app")
	if got != "acme/app" {
		t.Fatalf("repositoryName() = %q", got)
	}
	if _, err := url.Parse("https://github.com/" + got); err != nil {
		t.Fatalf("repository name did not form a URL: %v", err)
	}
}

func TestSubmitReviewSendsEventAndComment(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.URL.Path != "/repos/acme/app/pulls/3/reviews" {
			t.Errorf("unexpected endpoint: %s %s", request.Method, request.URL.Path)
		}
		if got := request.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("authorization = %q", got)
		}
		var body map[string]string
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body["event"] != "REQUEST_CHANGES" || body["body"] != "Please add a test." {
			t.Errorf("request body = %#v", body)
		}
		writer.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()

	client := newClient("test-token", server.Client(), server.URL)
	client.baseURL = server.URL
	if err := client.SubmitReview(context.Background(), PullRequest{Repository: "acme/app", Number: 3}, "REQUEST_CHANGES", "Please add a test."); err != nil {
		t.Fatal(err)
	}
}

func TestDiffRejectsURLsOutsideConfiguredAPIOrigin(t *testing.T) {
	tests := []struct {
		name string
		url  string
	}{
		{name: "different host", url: "https://example.com/repos/acme/app/pulls/3"},
		{name: "host with trusted prefix", url: "https://api.github.com.evil.example/repos/acme/app/pulls/3"},
		{name: "trusted host in user info", url: "https://api.github.com@evil.example/repos/acme/app/pulls/3"},
		{name: "different scheme", url: "http://api.github.com/repos/acme/app/pulls/3"},
		{name: "relative URL", url: "/repos/acme/app/pulls/3"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			requestSent := false
			transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
				requestSent = true
				return nil, errors.New("unexpected outbound request")
			})
			client := newClient("test-token", &http.Client{Transport: transport}, "https://api.github.com")
			pr := PullRequest{}
			pr.PullRequest.URL = test.url

			_, err := client.Diff(context.Background(), pr)
			if err == nil || !strings.Contains(err.Error(), "invalid pull request URL") {
				t.Fatalf("Diff() error = %v, want invalid pull request URL", err)
			}
			if requestSent {
				t.Fatal("Diff() sent a request for an untrusted URL")
			}
		})
	}
}

func TestEnrichSkipsPullRequestsOutsideConfiguredAPIOrigin(t *testing.T) {
	requestSent := false
	transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
		requestSent = true
		return nil, errors.New("unexpected outbound request")
	})
	client := newClient("test-token", &http.Client{Transport: transport}, "https://api.github.com")
	pr := PullRequest{}
	pr.PullRequest.URL = "https://api.github.com.evil.example/repos/acme/app/pulls/3"

	got := client.Enrich(context.Background(), []PullRequest{pr})
	if requestSent {
		t.Fatal("Enrich() sent a request for an untrusted URL")
	}
	if got[0].HeadSHA != "" {
		t.Fatalf("HeadSHA = %q, want empty for rejected URL", got[0].HeadSHA)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}
