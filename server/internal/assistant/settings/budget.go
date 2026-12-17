package settings

import "github.com/nwverse/persona/server/internal/i18n"

// The compact Assistant tool surface and pinned skill summaries are bounded by these four byte budgets.
// Each is saved by the owner through persona_settings; an unset or out-of-range value keeps the shipped default.
const (
	defaultToolStartupBudgetBytes      = 20_000
	defaultToolDiscoveryBudgetBytes    = 40_000
	defaultPinnedSkillSummaryBytes     = 8 << 10
	defaultPinnedSkillSummaryItemBytes = 2 << 10
	minToolBudgetBytes                 = 1024
	maxToolBudgetBytes                 = 128_000
	minPinnedSkillSummaryBytes         = 1024
	maxPinnedSkillSummaryBytes         = 32 << 10
	minPinnedSkillSummaryItemBytes     = 256
	maxPinnedSkillSummaryItemBytes     = 8 << 10
)

// ValidToolStartupBudgetBytes reports whether value is an accepted compact tool startup budget, 1 KiB to 128 KiB.
func ValidToolStartupBudgetBytes(value int) bool {
	return value >= minToolBudgetBytes && value <= maxToolBudgetBytes
}

// ToolStartupBudget returns the saved compact tool startup budget, or 20,000 bytes when unset or out of range.
func ToolStartupBudget(saved *int) int {
	if saved != nil && ValidToolStartupBudgetBytes(*saved) {
		return *saved
	}
	return defaultToolStartupBudgetBytes
}

// ValidateToolStartupBudgetBytes refuses a startup budget update outside the accepted range; an absent update is valid.
func ValidateToolStartupBudgetBytes(update *int) error {
	if update != nil && !ValidToolStartupBudgetBytes(*update) {
		return i18n.Err("assistant-settings_tool.bad_tool_startup_budget_bytes")
	}
	return nil
}

// ValidToolDiscoveryBudgetBytes reports whether value is an accepted tool discovery budget, 1 KiB to 128 KiB.
func ValidToolDiscoveryBudgetBytes(value int) bool {
	return value >= minToolBudgetBytes && value <= maxToolBudgetBytes
}

// ToolDiscoveryBudget returns the saved tool discovery (search) budget, or 40,000 bytes when unset or out of range.
func ToolDiscoveryBudget(saved *int) int {
	if saved != nil && ValidToolDiscoveryBudgetBytes(*saved) {
		return *saved
	}
	return defaultToolDiscoveryBudgetBytes
}

// ValidateToolDiscoveryBudgetBytes refuses a discovery budget update outside the accepted range; an absent update is valid.
func ValidateToolDiscoveryBudgetBytes(update *int) error {
	if update != nil && !ValidToolDiscoveryBudgetBytes(*update) {
		return i18n.Err("assistant-settings_tool.bad_tool_discovery_budget_bytes")
	}
	return nil
}

// ValidPinnedSkillSummaryBytes reports whether value is an accepted total pinned skill summary budget, 1 KiB to 32 KiB.
func ValidPinnedSkillSummaryBytes(value int) bool {
	return value >= minPinnedSkillSummaryBytes && value <= maxPinnedSkillSummaryBytes
}

// PinnedSkillSummaryBudget returns the saved total pinned skill summary budget, or 8 KiB when unset or out of range.
func PinnedSkillSummaryBudget(saved *int) int {
	if saved != nil && ValidPinnedSkillSummaryBytes(*saved) {
		return *saved
	}
	return defaultPinnedSkillSummaryBytes
}

// ValidatePinnedSkillSummaryBytes refuses a total budget update outside the accepted range; an absent update is valid.
func ValidatePinnedSkillSummaryBytes(update *int) error {
	if update != nil && !ValidPinnedSkillSummaryBytes(*update) {
		return i18n.Err("assistant-settings_tool.bad_pinned_skill_summary_bytes")
	}
	return nil
}

// ValidPinnedSkillSummaryItemBytes reports whether value is an accepted per-skill pinned summary budget, 256 B to 8 KiB.
func ValidPinnedSkillSummaryItemBytes(value int) bool {
	return value >= minPinnedSkillSummaryItemBytes && value <= maxPinnedSkillSummaryItemBytes
}

// PinnedSkillSummaryItemBudget returns the saved per-skill pinned summary budget, or 2 KiB when unset or out of range.
func PinnedSkillSummaryItemBudget(saved *int) int {
	if saved != nil && ValidPinnedSkillSummaryItemBytes(*saved) {
		return *saved
	}
	return defaultPinnedSkillSummaryItemBytes
}

// ValidatePinnedSkillSummaryItemBudget refuses a per-skill budget update outside the accepted range; an absent update is valid.
func ValidatePinnedSkillSummaryItemBudget(update *int) error {
	if update != nil && !ValidPinnedSkillSummaryItemBytes(*update) {
		return i18n.Err("assistant-settings_tool.bad_pinned_skill_summary_item_bytes")
	}
	return nil
}
