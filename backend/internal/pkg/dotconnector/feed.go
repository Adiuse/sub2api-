package dotconnector

import (
	"errors"
	"unicode/utf8"
)

// Normalized feed contract: adapters supply stable message IDs and explicit
// parent correlation from a verified Dot/room, not text similarity. This
// is not a parser for an undocumented upstream wire format.
type Role string

const (
	Owner Role = "owner"
	Dot   Role = "dot"
)

type FeedItem struct {
	ID          string
	ReplyTo     string
	Role        Role
	Text        string
	Attachments []string // opaque identifiers; never signed URLs or credentials
}

type FeedPage struct {
	Scope      Scope
	Generation string
	// After identifies the exclusive cursor supplied by the caller. Next
	// must advance to the final item if a nonempty page was supplied.
	After, Next string
	Items       []FeedItem
	More        bool
	Gap         bool // the adapter could not prove continuity
}

var ErrGap = errors.New("dot connector: history continuity cannot be proven")

const maxPageItems = 100
const maxPageBytes = 1 << 20

// ValidatePage rejects broken pagination and cross-room responses before any
// cursor can advance. The caller must persist the cursor only in the same
// transaction as processing the verified items.
func ValidatePage(b Binding, after string, p FeedPage) error {
	if !b.valid() || p.Scope != b.Scope || p.Generation != b.Generation || p.After != after || (after != "" && !validID(after)) {
		return ErrEvidence
	}
	if p.Gap {
		return ErrGap
	}
	if len(p.Items) > maxPageItems {
		return ErrEvidence
	}
	if len(p.Items) == 0 {
		if p.More || p.Next != after {
			return ErrGap
		}
		return nil
	}
	if p.Next != p.Items[len(p.Items)-1].ID || p.Next == after {
		return ErrGap
	}
	seen := map[string]bool{}
	total := 0
	for _, item := range p.Items {
		if !validID(item.ID) || item.ID == after || seen[item.ID] || (item.Role != Owner && item.Role != Dot) || !utf8.ValidString(item.Text) || len(item.Text) > maxMessageBytes || len(item.Attachments) > 16 || (item.ReplyTo != "" && (!validID(item.ReplyTo) || item.ReplyTo == item.ID)) {
			return ErrEvidence
		}
		seen[item.ID] = true
		total += len(item.Text)
		if total > maxPageBytes {
			return ErrEvidence
		}
		attachmentIDs := map[string]bool{}
		for _, id := range item.Attachments {
			if !validID(id) || attachmentIDs[id] {
				return ErrEvidence
			}
			attachmentIDs[id] = true
		}
	}
	return nil
}

// ReplyParts groups only messages explicitly linked to the known owner
// receipt. An unrelated Dot message, another owner message, or a gap never
// implies that a task completed. The caller separately verifies terminal
// evidence using Coordinator.Refresh.
func ReplyParts(b Binding, receipt string, pages ...FeedPage) ([]FeedItem, error) {
	if !validID(receipt) {
		return nil, ErrEvidence
	}
	if len(pages) == 0 || len(pages) > 100 {
		return nil, ErrGap
	}
	// Validate every page against the caller's verified binding; no page
	// can substitute a scope or connection generation.
	after := pages[0].After
	seen := map[string]bool{}
	var out []FeedItem
	for i, p := range pages {
		if i > 0 && !pages[i-1].More {
			return nil, ErrGap
		}
		if err := ValidatePage(b, after, p); err != nil {
			return nil, err
		}
		for _, m := range p.Items {
			if seen[m.ID] {
				return nil, ErrGap
			}
			seen[m.ID] = true
			if m.Role == Dot && m.ReplyTo == receipt {
				out = append(out, m)
			}
		}
		after = p.Next
	}
	if pages[len(pages)-1].More {
		return nil, ErrGap
	}
	return out, nil
}
