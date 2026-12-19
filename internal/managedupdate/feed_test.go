package managedupdate

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/updates"
)

type feedRoundTrip func(*http.Request) (*http.Response, error)

func (f feedRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func stablePageURL(page int) string {
	if page == 1 {
		return updates.Releases
	}
	return updates.Releases + "&page=" + strconv.Itoa(page)
}

func stableNextLink(page int) string {
	return fmt.Sprintf(`<https://api.github.com/repositories/1376961363/releases?per_page=25&page=%d>; rel="next"`, page)
}

func stableFeedResp(status int, body, link string) *http.Response {
	h := make(http.Header)
	if link != "" {
		h.Set("Link", link)
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body))}
}

func signedStableRelease(t *testing.T, key ed25519.PrivateKey, version, platform string) (Offer, map[string]any, map[string][]byte) {
	t.Helper()
	const base = "https://github.com/caelis-labs/caelis-bot/releases/download"
	m := Manifest{
		Schema: 1, Product: "caelisbot", Flavor: "bundled", Platform: platform,
		Channel: "stable", Version: version, Source: strings.Repeat("a", 40),
		BuildKind: "release", Launcher: Protocol, StateSchema: 1,
		File:   "caelisbot-" + version + "-" + platform + ".tar.gz",
		Length: 100, SHA256: strings.Repeat("a", 64),
		Runtime: RuntimePin{Version: "v0.97.1", Source: strings.Repeat("b", 40), SHA256: strings.Repeat("c", 64)},
	}
	for _, name := range []string{"caelisbot", "Helpers/caelis", "Resources/Caelis-Runtime.json", "Resources/Caelis-Runtime-LICENSE", "LICENSE", "ASSET-LICENSE.md", "Resources/Caelis-Protocol-LICENSE", "Resources/OpenClaw-Weixin-LICENSE", "Resources/Go-QRCode-LICENSE"} {
		mode := int64(0644)
		digest := strings.Repeat("d", 64)
		if name == "caelisbot" || name == "Helpers/caelis" {
			mode = 0755
		}
		if name == "Helpers/caelis" {
			digest = m.Runtime.SHA256
		}
		m.Members = append(m.Members, Member{Path: name, SHA256: digest, Length: 10, Mode: mode})
		m.ExpandedBytes += 10
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	sig := []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(key, data)))
	offer, err := Verify(data, sig, key.Public().(ed25519.PublicKey), platform, false)
	if err != nil {
		t.Fatal(err)
	}
	tag := "v" + version
	metaName := platform + "-update.json"
	files := map[string][]byte{
		base + "/" + tag + "/" + metaName:          data,
		base + "/" + tag + "/" + metaName + ".sig": sig,
	}
	assets := []map[string]string{
		{"name": metaName, "browser_download_url": base + "/" + tag + "/" + metaName},
		{"name": metaName + ".sig", "browser_download_url": base + "/" + tag + "/" + metaName + ".sig"},
		{"name": m.File, "browser_download_url": base + "/" + tag + "/" + m.File},
	}
	return offer, map[string]any{"tag_name": tag, "prerelease": false, "assets": assets}, files
}

func newProductionFixtureTrust(pub ed25519.PublicKey, rt http.RoundTripper) Trust {
	return Trust{
		Key:       pub,
		Base:      "https://github.com/caelis-labs/caelis-bot/releases/download",
		Feed:      updates.Releases,
		transport: rt,
	}
}

func TestProductionTrustUsesPaginatedFeedConstant(t *testing.T) {
	trust := ProductionTrust()
	if trust.Feed != updates.Releases || trust.Base != "https://github.com/caelis-labs/caelis-bot/releases/download" || trust.QA {
		t.Fatalf("unexpected production trust: %+v", trust)
	}
}

func TestManagedFeedPaginatesLargePagesAndSelectsHighestSignedOffer(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	offer381, rel381, files381 := signedStableRelease(t, key, "0.38.1", "linux-amd64")
	offer390, rel390, files390 := signedStableRelease(t, key, "0.39.0", "linux-amd64")

	// Model the measured 25-release ~1.34 MiB page size (< 2 MiB per page, > 2 MiB across 100 releases).
	pad := strings.Repeat("x", 52<<10)
	oldEntry := fmt.Sprintf(`{"tag_name":"v0.1.0","body":"%s"}`, pad)
	rel381JSON, _ := json.Marshal(rel381)
	rel390JSON, _ := json.Marshal(rel390)
	page1 := "[" + strings.Repeat(oldEntry+",", updates.ReleasesPerPage-1) + string(rel381JSON) + "]"
	page2 := "[" + strings.Repeat(oldEntry+",", updates.ReleasesPerPage-1) + string(rel390JSON) + "]"
	if len(page1) >= updates.MaxReleasePageBytes || len(page1)+len(page2) <= updates.MaxReleasePageBytes {
		t.Fatalf("fixture sizes unexpected: p1=%d p2=%d", len(page1), len(page2))
	}

	assets := map[string][]byte{}
	for k, v := range files381 {
		assets[k] = v
	}
	for k, v := range files390 {
		assets[k] = v
	}

	var calls []string
	// Serve assets through a real 302 redirect to confirm asset redirects remain allowed
	// separately from feed redirect refusal.
	redirectBase := "https://objects.githubusercontent.com/caelis-fixture/"
	trust := newProductionFixtureTrust(pub, feedRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls = append(calls, r.URL.String())
		u := r.URL.String()
		if _, ok := assets[u]; ok {
			resp := stableFeedResp(302, "", "")
			resp.Header.Set("Location", redirectBase+strings.TrimPrefix(u, "https://github.com/caelis-labs/caelis-bot/releases/download/"))
			return resp, nil
		}
		if strings.HasPrefix(u, redirectBase) {
			orig := "https://github.com/caelis-labs/caelis-bot/releases/download/" + strings.TrimPrefix(u, redirectBase)
			return stableFeedResp(200, string(assets[orig]), ""), nil
		}
		switch u {
		case stablePageURL(1):
			return stableFeedResp(200, page1, stableNextLink(2)+`, <https://api.github.com/repositories/1376961363/releases?per_page=25&page=2>; rel="last"`), nil
		case stablePageURL(2):
			return stableFeedResp(200, page2, `<`+stablePageURL(1)+`>; rel="first", <`+stablePageURL(1)+`>; rel="prev"`), nil
		default:
			t.Fatalf("unexpected URL: %s", u)
			return nil, errors.New("unexpected URL")
		}
	}))

	got, err := trust.Check(t.Context(), "0.38.0", "linux-amd64")
	if err != nil || got == nil || got.ID != offer390.ID || got.Manifest.Version != offer390.Manifest.Version {
		t.Fatalf("got=%+v err=%v calls=%v", got, err, calls)
	}
	if offer381.ID == offer390.ID {
		t.Fatal("distinct offers collided")
	}
}

func TestManagedFeedPreservesSignatureAndTrustedAssetChecksAcrossPages(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	_, rel, files := signedStableRelease(t, key, "0.39.0", "linux-amd64")
	page2, _ := json.Marshal([]any{rel})

	// Tampered manifest on page 2 must fail with signature_invalid.
	tampered := map[string][]byte{}
	for k, v := range files {
		cp := append([]byte(nil), v...)
		if strings.HasSuffix(k, "linux-amd64-update.json") {
			cp[1] ^= 1
		}
		tampered[k] = cp
	}
	trust := newProductionFixtureTrust(pub, feedRoundTrip(func(r *http.Request) (*http.Response, error) {
		if data, ok := tampered[r.URL.String()]; ok {
			return stableFeedResp(200, string(data), ""), nil
		}
		switch r.URL.String() {
		case stablePageURL(1):
			return stableFeedResp(200, "[]", stableNextLink(2)), nil
		case stablePageURL(2):
			return stableFeedResp(200, string(page2), ""), nil
		default:
			t.Fatalf("unexpected URL: %s", r.URL)
			return nil, errors.New("unexpected URL")
		}
	}))
	if got, err := trust.Check(t.Context(), "0.38.0", "linux-amd64"); got != nil || Code(err) != "signature_invalid" {
		t.Fatalf("tampered later manifest accepted: offer=%v err=%v", got, err)
	}

	// Untrusted asset URLs on page 2 must be ignored.
	untrustedRel, _ := json.Marshal([]any{map[string]any{
		"tag_name": "v0.39.0",
		"assets": []map[string]string{
			{"name": "linux-amd64-update.json", "browser_download_url": "https://evil.test/linux-amd64-update.json"},
			{"name": "linux-amd64-update.json.sig", "browser_download_url": "https://evil.test/linux-amd64-update.json.sig"},
		},
	}})
	trust.transport = feedRoundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case stablePageURL(1):
			return stableFeedResp(200, "[]", stableNextLink(2)), nil
		case stablePageURL(2):
			return stableFeedResp(200, string(untrustedRel), ""), nil
		default:
			t.Fatalf("untrusted asset requested: %s", r.URL)
			return nil, errors.New("unexpected URL")
		}
	})
	if got, err := trust.Check(t.Context(), "0.38.0", "linux-amd64"); got != nil || err != nil {
		t.Fatalf("untrusted asset produced offer/error: offer=%v err=%v", got, err)
	}

	// Mismatched tag vs signed manifest must keep release_mismatch.
	_, mismatchRel, mismatchFiles := signedStableRelease(t, key, "0.39.0", "linux-amd64")
	mismatchRel["tag_name"] = "v0.39.1"
	mismatchAssets := mismatchRel["assets"].([]map[string]string)
	remapped := map[string][]byte{}
	for i := range mismatchAssets {
		oldURL := mismatchAssets[i]["browser_download_url"]
		newURL := strings.ReplaceAll(oldURL, "/v0.39.0/", "/v0.39.1/")
		mismatchAssets[i]["browser_download_url"] = newURL
		if data, ok := mismatchFiles[oldURL]; ok {
			remapped[newURL] = data
		}
	}
	pageMismatch, _ := json.Marshal([]any{mismatchRel})
	trust.transport = feedRoundTrip(func(r *http.Request) (*http.Response, error) {
		if data, ok := remapped[r.URL.String()]; ok {
			return stableFeedResp(200, string(data), ""), nil
		}
		return stableFeedResp(200, string(pageMismatch), ""), nil
	})
	if got, err := trust.Check(t.Context(), "0.38.0", "linux-amd64"); got != nil || Code(err) != "release_mismatch" {
		t.Fatalf("expected release_mismatch, got offer=%v err=%v", got, err)
	}
}

func TestManagedFeedLimitsLinksRedirectsAndIncompleteScans(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	_, rel, files := signedStableRelease(t, key, "0.39.0", "linux-amd64")
	page1WithOffer, _ := json.Marshal([]any{rel})

	// Reject per_page=100 and untrusted starting feeds before issuing any HTTP request.
	for _, start := range []string{
		"https://api.github.com/repos/caelis-labs/caelis-bot/releases?per_page=100",
		"https://evil.test/repos/caelis-labs/caelis-bot/releases?per_page=25",
		"http://127.0.0.1:8080/releases",
	} {
		trust := Trust{Key: pub, Base: "https://github.com/caelis-labs/caelis-bot/releases/download", Feed: start,
			transport: feedRoundTrip(func(r *http.Request) (*http.Response, error) {
				t.Fatalf("untrusted start feed requested: %s", r.URL)
				return nil, nil
			})}
		if got, err := trust.Check(t.Context(), "0.38.0", "linux-amd64"); got != nil || Code(err) != "feed_invalid" {
			t.Fatalf("start=%s got offer=%v err=%v code=%s", start, got, err, Code(err))
		}
	}

	// Refuse feed redirects while preserving redirect_denied code.
	for _, target := range []string{"https://evil.test/releases", stablePageURL(2)} {
		var calls int
		trust := newProductionFixtureTrust(pub, feedRoundTrip(func(r *http.Request) (*http.Response, error) {
			calls++
			resp := stableFeedResp(302, "", "")
			resp.Header.Set("Location", target)
			return resp, nil
		}))
		if got, err := trust.Check(t.Context(), "0.38.0", "linux-amd64"); got != nil || Code(err) != "redirect_denied" || calls != 1 {
			t.Fatalf("redirect target=%s offer=%v err=%v code=%s calls=%d", target, got, err, Code(err), calls)
		}
	}

	// Incomplete/oversized/malformed page 2 must discard a verified page-1 offer and preserve error codes.
	for _, tc := range []struct {
		name string
		link string
		body string
		code string
	}{
		{"oversized_page", stableNextLink(2), strings.Repeat(" ", updates.MaxReleasePageBytes+1), "response_invalid"},
		{"too_many_entries", stableNextLink(2), "[" + strings.Repeat("{},", updates.ReleasesPerPage) + "{}]", "feed_invalid"},
		{"null_page", stableNextLink(2), "null", "feed_invalid"},
		{"invalid_json", stableNextLink(2), `[{"tag_name":`, "feed_invalid"},
		{"missing_next", stableNextLink(2) + ", <" + stablePageURL(3) + `>; rel="last"`, "[]", "feed_invalid"},
		{"cycle", stableNextLink(2), "[]", "feed_invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page2Link := ""
			if tc.name == "cycle" {
				page2Link = stableNextLink(1)
			}
			trust := newProductionFixtureTrust(pub, feedRoundTrip(func(r *http.Request) (*http.Response, error) {
				if data, ok := files[r.URL.String()]; ok {
					return stableFeedResp(200, string(data), ""), nil
				}
				switch r.URL.String() {
				case stablePageURL(1):
					return stableFeedResp(200, string(page1WithOffer), tc.link), nil
				case stablePageURL(2):
					return stableFeedResp(200, tc.body, page2Link), nil
				default:
					t.Fatalf("unexpected URL: %s", r.URL)
					return nil, nil
				}
			}))
			if got, err := trust.Check(t.Context(), "0.38.0", "linux-amd64"); got != nil || Code(err) != tc.code {
				t.Fatalf("got offer=%v err=%v code=%s want=%s", got, err, Code(err), tc.code)
			}
		})
	}

	// Reaching MaxReleasePages with another next page must discard the verified page-1 offer.
	trust := newProductionFixtureTrust(pub, feedRoundTrip(func(r *http.Request) (*http.Response, error) {
		if data, ok := files[r.URL.String()]; ok {
			return stableFeedResp(200, string(data), ""), nil
		}
		for p := 1; p <= updates.MaxReleasePages; p++ {
			if r.URL.String() == stablePageURL(p) {
				body := "[]"
				if p == 1 {
					body = string(page1WithOffer)
				}
				return stableFeedResp(200, body, stableNextLink(p+1)), nil
			}
		}
		t.Fatalf("exceeded page limit: %s", r.URL)
		return nil, nil
	}))
	if got, err := trust.Check(t.Context(), "0.38.0", "linux-amd64"); got != nil || Code(err) != "feed_invalid" {
		t.Fatalf("page limit escaped: offer=%v err=%v code=%s", got, err, Code(err))
	}

	// A single transient 503 on page 2 recovers; persistent 503 discards page-1 offer with feed_unavailable.
	var attempts atomic.Int32
	trust.transport = feedRoundTrip(func(r *http.Request) (*http.Response, error) {
		if data, ok := files[r.URL.String()]; ok {
			return stableFeedResp(200, string(data), ""), nil
		}
		switch r.URL.String() {
		case stablePageURL(1):
			return stableFeedResp(200, string(page1WithOffer), stableNextLink(2)), nil
		case stablePageURL(2):
			if attempts.Add(1) == 1 {
				return stableFeedResp(503, "", ""), nil
			}
			return stableFeedResp(200, "[]", ""), nil
		default:
			t.Fatalf("unexpected URL: %s", r.URL)
			return nil, nil
		}
	})
	if got, err := trust.Check(t.Context(), "0.38.0", "linux-amd64"); err != nil || got == nil || attempts.Load() != 2 {
		t.Fatalf("single transient 503 failed: offer=%v err=%v attempts=%d", got, err, attempts.Load())
	}

	attempts.Store(0)
	trust.transport = feedRoundTrip(func(r *http.Request) (*http.Response, error) {
		if data, ok := files[r.URL.String()]; ok {
			return stableFeedResp(200, string(data), ""), nil
		}
		switch r.URL.String() {
		case stablePageURL(1):
			return stableFeedResp(200, string(page1WithOffer), stableNextLink(2)), nil
		case stablePageURL(2):
			attempts.Add(1)
			return stableFeedResp(503, "", ""), nil
		default:
			t.Fatalf("unexpected URL: %s", r.URL)
			return nil, nil
		}
	})
	if got, err := trust.Check(t.Context(), "0.38.0", "linux-amd64"); got != nil || Code(err) != "feed_unavailable" || attempts.Load() != 2 {
		t.Fatalf("persistent 503 leaked offer: offer=%v err=%v code=%s attempts=%d", got, err, Code(err), attempts.Load())
	}

	// Cancellation must stop before issuing requests.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	trust.transport = feedRoundTrip(func(r *http.Request) (*http.Response, error) {
		t.Fatalf("cancelled check requested: %s", r.URL)
		return nil, nil
	})
	if _, err := trust.Check(ctx, "0.38.0", "linux-amd64"); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestManagedQAFeedRejectsLinkRedirectsAndOversizedPages(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		link   string
		code   string
	}{
		{"link_header", 200, "[]", `<http://127.0.0.1:9999/releases?page=2>; rel="next"`, "feed_invalid"},
		{"null_body", 200, "null", "", "feed_invalid"},
		{"too_many_entries", 200, "[" + strings.Repeat("{},", updates.ReleasesPerPage) + "{}]", "", "feed_invalid"},
		{"oversized_body", 200, strings.Repeat(" ", updates.MaxReleasePageBytes+1), "", "response_invalid"},
		{"redirect", 302, "", "", "redirect_denied"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trust := Trust{
				QA:   true,
				Base: "http://127.0.0.1:9999/releases/download",
				Feed: "http://127.0.0.1:9999/releases",
				transport: feedRoundTrip(func(r *http.Request) (*http.Response, error) {
					resp := stableFeedResp(tc.status, tc.body, tc.link)
					if tc.status == 302 {
						resp.Header.Set("Location", "http://127.0.0.1:9999/other")
					}
					return resp, nil
				}),
			}
			if got, err := trust.Check(t.Context(), "0.17.1-qa.1", "linux-arm64"); got != nil || Code(err) != tc.code {
				t.Fatalf("got offer=%v err=%v code=%s want=%s", got, err, Code(err), tc.code)
			}
		})
	}
}
