package agent

// Context compaction policy: retries are bounded, and if the pinned contract
// still cannot fit, token growth is capped by both the model window and a
// relative expansion limit. These helpers are intentionally pure so they can
// be used by compaction and tested without a live model.
const (
	contextCompactionMaxAttempts = 3
	contextExpansionFactor       = 1.5
	contextOutputReserveTokens   = 4096
	contextToolReserveTokens     = 2048
)

// contextTokenBudget returns the soft and hard prompt-token budgets.
// base is the pre-compaction prompt estimate; window is the model context
// window. A non-positive window means the caller has no window data and only
// the relative cap applies.
func contextTokenBudget(base, window int) (soft, hard int) {
	if base < 0 {
		base = 0
	}
	relative := int(float64(base) * contextExpansionFactor)
	if relative < base {
		relative = base
	}
	hard = relative
	if window > 0 {
		windowCap := window - contextOutputReserveTokens - contextToolReserveTokens
		if windowCap < 1 {
			windowCap = 1
		}
		if windowCap < hard {
			hard = windowCap
		}
	}
	soft = base
	if soft > hard {
		soft = hard
	}
	return soft, hard
}

// contextContractConflict reports whether the pinned contract cannot be kept
// within the hard token budget. A conflict must pause high-risk work instead of
// silently dropping constraints.
func contextContractConflict(pinnedTokens, base, window int) bool {
	if pinnedTokens <= 0 {
		return false
	}
	_, hard := contextTokenBudget(base, window)
	return pinnedTokens > hard
}
