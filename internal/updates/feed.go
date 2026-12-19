package updates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Asset metadata alone can push 100 releases past 2 MiB. Keep the
// 1,000-release horizon while bounding each decoded page independently.
const (
	ReleasesPerPage     = 25
	Releases            = "https://api.github.com/repos/caelis-labs/caelis-bot/releases?per_page=25"
	MaxReleasePages     = 1000 / ReleasesPerPage
	MaxReleasePageBytes = 2 << 20
	maxReleaseLinkBytes = 8192
)

var (
	// ErrIncompleteReleaseFeed indicates a truncated or malformed release scan.
	ErrIncompleteReleaseFeed = errors.New("release feed is incomplete")
	// ErrInvalidReleaseFeed indicates untrusted or malformed pagination metadata.
	ErrInvalidReleaseFeed = errors.New("invalid release pagination")
	// ErrReleaseFeedRedirect indicates the release feed attempted an HTTP redirect.
	ErrReleaseFeedRedirect = errors.New("release feed redirect refused")
	// ErrReleaseResponseTooLarge indicates a response exceeded the configured byte limit.
	ErrReleaseResponseTooLarge = errors.New("update response too large")
	// ErrReleaseResponseInvalid indicates reading a response body failed.
	ErrReleaseResponseInvalid = errors.New("update response unreadable")
	// ErrReleasePageTooManyEntries indicates a page exceeded ReleasesPerPage.
	ErrReleasePageTooManyEntries = errors.New("release page has too many entries")
	// ErrReleaseFeedUnavailable indicates a 5xx response from the release server.
	ErrReleaseFeedUnavailable = errors.New("update server unavailable")
	// ErrReleaseFeedStatus indicates a non-200 HTTP response from the release server.
	ErrReleaseFeedStatus = errors.New("unexpected release feed HTTP status")
)

// ReleaseAsset describes one asset entry from the GitHub Releases API.
type ReleaseAsset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
}

// Release describes one release entry from the GitHub Releases API.
type Release struct {
	Tag        string         `json:"tag_name"`
	Draft      bool           `json:"draft"`
	Prerelease bool           `json:"prerelease"`
	Assets     []ReleaseAsset `json:"assets"`
}

// ReleaseFeedOptions configures a bounded GitHub Releases API scan.
type ReleaseFeedOptions struct {
	Client    *http.Client
	Feed      string
	UserAgent string
	RetryOnce bool
}

// ReleasePageURL validates and canonicalizes a GitHub Releases API page URL for this repository.
func ReleasePageURL(raw string) (string, int, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "api.github.com" || u.User != nil || u.Fragment != "" || u.RawPath != "" || u.Opaque != "" ||
		(u.Path != "/repos/caelis-labs/caelis-bot/releases" && u.Path != "/repositories/1376961363/releases") {
		return "", 0, fmt.Errorf("%w: untrusted release pagination", ErrInvalidReleaseFeed)
	}
	// GitHub's Link uses this repository's immutable numeric ID. Canonicalize
	// both permitted paths to the same named endpoint; never follow another repo.
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(q["per_page"]) != 1 || q.Get("per_page") != strconv.Itoa(ReleasesPerPage) || len(q) > 2 {
		return "", 0, fmt.Errorf("%w: invalid release pagination parameters", ErrInvalidReleaseFeed)
	}
	page := 1
	if values, ok := q["page"]; ok {
		if len(values) != 1 {
			return "", 0, fmt.Errorf("%w: invalid release page", ErrInvalidReleaseFeed)
		}
		page, err = strconv.Atoi(values[0])
		if err != nil || page < 1 || strconv.Itoa(page) != values[0] {
			return "", 0, fmt.Errorf("%w: invalid release page", ErrInvalidReleaseFeed)
		}
	} else if len(q) != 1 {
		return "", 0, fmt.Errorf("%w: invalid release pagination parameters", ErrInvalidReleaseFeed)
	}
	normalized := Releases
	if page > 1 {
		normalized += "&page=" + strconv.Itoa(page)
	}
	return normalized, page, nil
}

// ReleaseScan tracks the furthest promised page across a scan so a later
// response without Link cannot erase an earlier promise of more pages.
type ReleaseScan struct{ furthest int }

// NextPage validates Link headers and returns the next consecutive page URL, or "" when complete.
func (scan *ReleaseScan) NextPage(header http.Header, current int) (string, error) {
	links := strings.Join(header.Values("Link"), ",")
	if len(links) > maxReleaseLinkBytes {
		return "", fmt.Errorf("%w: release pagination header too large", ErrInvalidReleaseFeed)
	}
	var next string
	for _, link := range strings.Split(links, ",") {
		link = strings.TrimSpace(link)
		if link == "" {
			continue
		}
		end := strings.IndexByte(link, '>')
		if !strings.HasPrefix(link, "<") || end < 1 {
			return "", fmt.Errorf("%w: invalid release pagination link", ErrInvalidReleaseFeed)
		}
		_, params, err := mime.ParseMediaType("application/link" + link[end+1:])
		if err != nil || params["rel"] == "" {
			return "", fmt.Errorf("%w: invalid release pagination relation", ErrInvalidReleaseFeed)
		}
		target, page, err := ReleasePageURL(link[1:end])
		if err != nil {
			return "", err
		}
		scan.furthest = max(scan.furthest, page)
		for _, rel := range strings.Fields(params["rel"]) {
			if rel == "next" {
				if next != "" || page != current+1 {
					return "", fmt.Errorf("%w: cyclic or non-sequential release pagination", ErrInvalidReleaseFeed)
				}
				next = target
			}
		}
	}
	if next == "" && scan.furthest > current {
		return "", fmt.Errorf("%w: missing next page", ErrIncompleteReleaseFeed)
	}
	return next, nil
}

// ReadBoundedResponse performs a GET request and bounds decoded body bytes.
func ReadBoundedResponse(ctx context.Context, client *http.Client, address, userAgent, accept string, limit int64) ([]byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, nil, err
	}
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 && resp.StatusCode < 600 {
		return nil, nil, fmt.Errorf("%w: HTTP %d", ErrReleaseFeedUnavailable, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("%w: HTTP %d", ErrReleaseFeedStatus, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", ErrReleaseResponseInvalid, err)
	}
	if int64(len(body)) > limit {
		return nil, nil, ErrReleaseResponseTooLarge
	}
	return body, resp.Header, nil
}

// ScanReleasePages reads every linked GitHub Releases API page for this repository
// starting at page 1. Feed redirects are always refused; callers should discard
// any accumulated selection when ScanReleasePages returns a non-nil error.
func ScanReleasePages(ctx context.Context, opt ReleaseFeedOptions, visit func([]Release) error) error {
	next, first, err := ReleasePageURL(opt.Feed)
	if err != nil {
		return err
	}
	if first != 1 {
		return fmt.Errorf("%w: scan must start at page one", ErrIncompleteReleaseFeed)
	}
	feedHTTP := http.Client{}
	if opt.Client != nil {
		feedHTTP = *opt.Client
	}
	// Feed redirects cannot change the repository, skip a page or escape the pagination budget.
	feedHTTP.CheckRedirect = func(*http.Request, []*http.Request) error { return ErrReleaseFeedRedirect }
	var scan ReleaseScan
	retried := false
	for page := 1; ; page++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, header, err := ReadBoundedResponse(ctx, &feedHTTP, next, opt.UserAgent, "application/vnd.github+json", MaxReleasePageBytes)
		// Spend at most one extra GET per scan, on the same trusted page.
		// Never retry selection, signature failures or installation effects.
		if opt.RetryOnce && !retried && (errors.Is(err, ErrReleaseFeedUnavailable) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) || os.IsTimeout(err)) {
			retried = true
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
			data, header, err = ReadBoundedResponse(ctx, &feedHTTP, next, opt.UserAgent, "application/vnd.github+json", MaxReleasePageBytes)
		}
		if err != nil {
			return err
		}
		var releases []Release
		if json.Unmarshal(data, &releases) != nil || releases == nil {
			return fmt.Errorf("%w: invalid release page", ErrIncompleteReleaseFeed)
		}
		if len(releases) > ReleasesPerPage {
			return ErrReleasePageTooManyEntries
		}
		if err := visit(releases); err != nil {
			return err
		}
		next, err = scan.NextPage(header, page)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if next == "" {
			return nil
		}
		if page == MaxReleasePages {
			return fmt.Errorf("%w: %d page limit", ErrIncompleteReleaseFeed, MaxReleasePages)
		}
	}
}
