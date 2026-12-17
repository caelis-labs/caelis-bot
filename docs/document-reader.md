# Built-in file reader

Desktop file links use the existing preview window. The paired Web client uses
the same reader in the existing download dialog. A selection contains an owned
file ID and display name. The host resolves and checks the file for each read.
Native local-chat references require the original desktop file registration.
The Web API accepts artifact IDs only and cannot invoke a desktop application.
Closing or changing a selection invalidates outstanding UI reads. A later read
of a deleted, unavailable or replaced local file fails in place.

| Format | Built-in behavior and limits |
| --- | --- |
| UTF-8 HTML, HTM | Opens directly as an offline document. Supports local interactions described below. No partial page over 16 MiB. Above 80,000 elements the reader shows only escaped text in 128 Ki code-unit chunks. |
| Markdown, MD | GFM and source. Inline HTML is skipped, links render as text, images as descriptions. |
| UTF-8 text, source, configuration | Selectable plain text including JSON, YAML, TOML, INI, XML, logs, Makefile, Dockerfile, TS, Go and Python. No evaluation. |
| CSV, TSV | Header and scrollable rows or source. Quoted separators, doubled quotes and embedded line breaks are supported. The grid stops at 500 rows, 100 columns or 5,000 cells. |
| PDF | Bundled PDF.js renders one page onto a canvas, with paging, zoom and fit. No PDF actions, forms, annotation links or password prompts. Some fonts and codecs may be unavailable. |
| PNG, JPEG, GIF, WebP | Fit to window and zoom. PDF and images have a 16 MiB file limit. |
| DOCX, XLSX, PPTX | The native Go host reads body text, cached cell values and slide text from standard numbered OOXML parts. The file and total selected XML are each limited to 16 MiB. No layout, macros, linked resources, formula evaluation, encrypted documents or relationship traversal. |
| Legacy Office, RTF, ODF, iWork, EPUB | Ordinary single files can be handed to an installed default application by an explicit desktop click. Web offers download. |

Text, Markdown, tabular and extracted Office output use the bounded 256 KiB
preview with an inline notice for partial content. Copying a whole text file
has a separate 1 MiB limit. Existing A2UI previews retain their own policy.

### Offline HTML

Static pages retain an opaque, script-disabled frame. An inline classic script
or supported handler selects a separate opaque frame. Its only browser script
is the bundled reader, pinned by a CSP hash. Only this asset permits
same-origin framing on the Web server. The main application keeps
its existing CSP and framing restrictions. A fresh message port receives the
selected text once, after the parent matches the sending window, opaque
origin and per-document token. No application operation is accepted.

The reader runs document code inside a fresh QuickJS WebAssembly context.
A small DOM adapter passes strings and element numbers. It supports lookup,
text and sanitized HTML updates, classes, inputs, keyboard and click handlers,
and basic dialogs. Storage is in memory and disappears when the preview
closes or changes. The VM has a 32 MiB heap limit and a 512 KiB stack limit.
Initialization and each event have a 250 ms interrupt deadline and a bounded
DOM transfer budget. Unsupported APIs and script failures can leave only
the static parts of a report visible.

Both initial and generated markup pass through the same inert template
filter. It retains inline raster data and simple SVG shapes. The guest has
no native bridge, browser window, file picker, network, navigation, external
scripts, module loader or persistent browser storage. Forms cannot submit.
A dialog form becomes an inert group whose button can close the dialog.
The reader does not implement a full browser DOM or asynchronous web APIs.

The Office path avoids launching a document handler or resolving external
references during preview. Full fidelity requires the user to choose an
external application. The native launcher validates a local regular file,
allowed extension, mode and executable signatures. HTML, executable and
script types, shortcuts, schemes and unknown extensions are excluded.
After an explicit handoff the chosen application's own policies apply.

## Reproduce with synthetic files

Use a separate disposable profile per Web engine. Each pairing code is
single-use. Keep the profile and generated samples outside version control.

```sh
source script/env.sh
profile="$(mktemp -d)"
export BOT_READER_SAMPLES="$profile/samples.json"
BOT_READER_PROFILE="$profile" go test -count=1 -tags private_mac_apis ./internal/desktop -run '^TestDocumentReader$'
npm run build
export BOT_PREVIEW_SURFACE=artifact-preview BOT_PREVIEW_FIXTURE=document-reader
node script/bubble-preview.mjs "$profile/url"
```

Open the generated fixture URL in Playwright and run the function in
`script/document-reader-browser.mjs` with the page. For the macOS WKWebView
fixture use `script/build_and_run.sh --chat-preview` with the same exports.
Both use synthetic host responses generated by the Go test.

For the authenticated Web path, run
`go run -tags webfixture ./cmd/web-fixture -reader -data-dir "$profile" -listen 127.0.0.1:49763 -origin http://127.0.0.1:49763`.
Pass the page and the generated profile pairing code to the function in
`script/document-reader-web-browser.mjs`. Do not print or archive the code.
The test uses the Web file route for static and interactive HTML, PDF, PNG and CSV.
The browser tests exercise the built UI. Only the Web test uses an authenticated
HTTP file route. The macOS preview is a WKWebView fixture with a synthetic
transport, separate from the installed Wails application.
