// Package botpolicy owns fixed product tool policies, independent of provider wire and OS.
// Native execution policy remains authoritative.
package botpolicy

// ApprovedTools lists built-in Bot tools that need no review.
// Presentation and stopping owned work are product-local operations.
// Worker interaction coordination is Bot-owned; the host restricts it to
// original Worker requests and native choices. Starting/steering work and
// schedule or callback updates use automatic review.
// It grants neither worker execution nor arbitrary MCP/server-wide approval.
func ApprovedTools() []string {
	return []string{"tasks", "interactions", "schedule"}
}
