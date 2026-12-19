package updates

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func feedPageURL(page int) string {
	if page == 1 {
		return Releases
	}
	return Releases + "&page=" + strconv.Itoa(page)
}

func feedNextLink(page int) string {
	return fmt.Sprintf(`<https://api.github.com/repositories/1376961363/releases?per_page=25&page=%d>; rel="next"`, page)
}

func feedResponse(status int, body, link string) *http.Response {
	h := make(http.Header)
	if link != "" {
		h.Set("Link", link)
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body))}
}

func TestCheckTargetPaginatesAndDiscardsPartialOfferOnLaterFailure(t *testing.T) {
	// Simulate 25-entry pages around the measured ~1.34 MiB size without crossing 2 MiB.
	pad := strings.Repeat("x", 50<<10)
	oldEntry := fmt.Sprintf(`{"tag_name":"v0.1.0","body":"%s"}`, pad)
	page1 := "[" + strings.Repeat(oldEntry+",", ReleasesPerPage-1) + oldEntry + "]"
	page2 := `[{"tag_name":"v0.39.0","assets":[{"name":"Caelis-Bot-0.39.0-macos-arm64.dmg"}]}]`

	var calls []string
	client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		calls = append(calls, r.URL.String())
		switch r.URL.String() {
		case feedPageURL(1):
			return feedResponse(200, page1, feedNextLink(2)), nil
		case feedPageURL(2):
			return feedResponse(200, page2, ""), nil
		default:
			t.Fatalf("unexpected request: %s", r.URL)
			return nil, nil
		}
	})}
	got := checkTarget(context.Background(), client, "0.38.0", "darwin", "arm64")
	if got.State != "available" || got.Latest != "v0.39.0" || len(calls) != 2 {
		t.Fatalf("got %+v calls=%v", got, calls)
	}

	// Page 1 candidate must not escape when page 2 is incomplete or fails.
	calls = nil
	client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls = append(calls, r.URL.String())
		switch r.URL.String() {
		case feedPageURL(1):
			return feedResponse(200, page2, feedNextLink(2)), nil
		case feedPageURL(2):
			return feedResponse(200, strings.Repeat(" ", MaxReleasePageBytes+1), ""), nil
		default:
			t.Fatalf("unexpected request: %s", r.URL)
			return nil, nil
		}
	})
	got = checkTarget(context.Background(), client, "0.38.0", "darwin", "arm64")
	if got.State != "unavailable" || got.Latest != "" || len(calls) != 2 {
		t.Fatalf("partial result leaked on later-page failure: %+v calls=%v", got, calls)
	}
}

func TestScanReleasePagesRejectsPerPage100AndWrapsErrors(t *testing.T) {
	err := ScanReleasePages(context.Background(), ReleaseFeedOptions{
		Client: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
			t.Fatalf("untrusted feed requested: %s", r.URL)
			return nil, nil
		})},
		Feed: "https://api.github.com/repos/caelis-labs/caelis-bot/releases?per_page=100",
	}, func([]Release) error { return nil })
	if !errors.Is(err, ErrInvalidReleaseFeed) {
		t.Fatalf("expected ErrInvalidReleaseFeed, got %v", err)
	}

	client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		return feedResponse(200, strings.Repeat(" ", MaxReleasePageBytes+1), ""), nil
	})}
	err = ScanReleasePages(context.Background(), ReleaseFeedOptions{Client: client, Feed: Releases}, func([]Release) error { return nil })
	if !errors.Is(err, ErrReleaseResponseTooLarge) {
		t.Fatalf("expected ErrReleaseResponseTooLarge, got %v", err)
	}

	client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		return feedResponse(302, "", ""), nil
	})
	err = ScanReleasePages(context.Background(), ReleaseFeedOptions{Client: client, Feed: Releases}, func([]Release) error { return nil })
	if !errors.Is(err, ErrReleaseFeedStatus) {
		t.Fatalf("expected ErrReleaseFeedStatus on bare 302 without Location, got %v", err)
	}

	client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		resp := feedResponse(302, "", "")
		resp.Header.Set("Location", feedPageURL(2))
		return resp, nil
	})
	err = ScanReleasePages(context.Background(), ReleaseFeedOptions{Client: client, Feed: Releases}, func([]Release) error { return nil })
	if !errors.Is(err, ErrReleaseFeedRedirect) {
		t.Fatalf("expected ErrReleaseFeedRedirect, got %v", err)
	}
}
