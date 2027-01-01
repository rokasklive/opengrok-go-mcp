// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"slices"
	"strings"

	"github.com/rokasklive/opengrok-go-mcp/internal/config"
)

// Warning is a structured, machine-readable contract signal (L2).
type Warning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// WarningFields carries structured warnings and a legacy joined warning string.
type WarningFields struct {
	Warning  *string   `json:"warning,omitempty"`
	Warnings []Warning `json:"warnings,omitempty"`
}

const (
	warnPageSizeTruncated    = "PAGE_SIZE_TRUNCATED"
	warnCommitsSpanPages     = "COMMITS_SPAN_PAGES"
	warnCommitsLimited       = "COMMITS_PER_FILE_LIMITED"
	warnCommonWords          = "COMMON_WORDS_IGNORED"
	warnCommitsOmitted       = "COMMITS_WITHOUT_ALL_WORDS"
	warnPageSizeCapped       = "PAGE_SIZE_CAPPED"
	warnAutoQuotedQuery      = "AUTO_QUOTED_QUERY"
	warnLooseWordSearch      = "LOOSE_WORD_SEARCH"
	warnPathExcludeProject   = "PATH_EXCLUDE_MATCHES_PROJECT"
	warnFieldsAsText         = "INLINE_FIELDS_SEARCHED_AS_TEXT"
	warnHighHitCount         = "HIGH_HIT_COUNT"
	warnSortUnsupported      = "SORT_UNSUPPORTED"
	warnSortFileTime         = "SORT_DATE_IS_FILE_TIME"
	warnKindFilterPageLocal  = "KIND_FILTER_PAGE_LOCAL"
	warnSymbolNamesMissing   = "SYMBOL_NAMES_UNAVAILABLE"
	warnParametersOmitted    = "PARAMETERS_OMITTED"
	warnMembersOmitted       = "MEMBERS_OMITTED"
	warnFewFiles             = "REFERENCES_IN_FEW_FILES"
	warnFieldsPickFiles      = "INLINE_FIELDS_PICK_FILES"
	warnLargeSymbolList      = "LARGE_SYMBOL_LIST"
	warnFileListTruncated    = "FILE_LIST_TRUNCATED"
	warnExpansionIncomplete  = "EXPANSION_INCOMPLETE"
	warnExpansionBudgetHigh  = "EXPANSION_BUDGET_HIGH"
	warnFileReadFailed       = "FILE_READ_FAILED"
	warnStaleSearchHit       = "STALE_SEARCH_HIT"
	warnUncertainAttribution = "ATTRIBUTION_UNCERTAIN"
	warnNoDefinitionFound    = "NO_DEFINITION_FOUND"
	warnAmbiguousSymbol      = "AMBIGUOUS_SYMBOL"
	warnNoHistory            = "NO_HISTORY"
	warnCommitFilesOmitted   = "COMMIT_FILES_OMITTED"
	warnOldProjectCopy       = "PROJECT_COPY_MAY_BE_OLD"
	warnNoCommitDate         = "NEWEST_COMMIT_UNKNOWN"
	warnMessagesShortened    = "COMMIT_MESSAGES_SHORTENED"
	warnOutlineTruncated     = "OUTLINE_TRUNCATED"
	warnNoAnnotations        = "ANNOTATIONS_UNAVAILABLE"
	warnBestEffortImpl       = "BEST_EFFORT_IMPLEMENTATION"
	warnNoResults            = "NO_RESULTS"
	warnFileTypeNoMatch      = "FILE_TYPE_NO_MATCH"
	warnLinesShortened       = "LINES_SHORTENED"
	warnReplyLimited         = "REPLY_SIZE_LIMITED"
	warnContextWindowCapped  = "CONTEXT_WINDOW_CAPPED"
	warnFirstMatchOnly       = "FIRST_MATCH_ONLY"
	warnLineNumberUnknown    = "LINE_NUMBER_UNKNOWN"
)

type warningSet struct {
	items []Warning
}

func newWarningSet() *warningSet {
	return &warningSet{}
}

func (w *warningSet) add(code, message string) {
	if message == "" {
		return
	}
	w.items = append(w.items, Warning{Code: code, Message: message})
}

func (w *warningSet) addStaleSearchHit() {
	w.addOnce(warnStaleSearchHit, "Some indexed lines are past the end of the fetched file. The affected hits link to the file. Read the file or narrow the search to verify the current location.")
}

func (w *warningSet) addUncertainAttribution() {
	w.addOnce(warnUncertainAttribution, "Some hits could not be attributed to a project. Retry the search with one verified project to obtain source and links.")
}

func (w *warningSet) addOnce(code, message string) {
	for _, item := range w.items {
		if item.Code == code {
			return
		}
	}
	w.add(code, message)
}

// totalResults returns n, or nil if a warning says that results can be missing or that
// one of them can stand for several.
func (w *warningSet) totalResults(n int) *int {
	incomplete := []string{warnCommitsLimited, warnFirstMatchOnly, warnLineNumberUnknown, warnSymbolNamesMissing, warnUncertainAttribution}
	if slices.ContainsFunc(w.items, func(item Warning) bool { return slices.Contains(incomplete, item.Code) }) {
		return nil
	}
	return &n
}

func (w *warningSet) merge(other WarningFields) {
	if len(other.Warnings) > 0 {
		for _, warning := range other.Warnings {
			if !slices.Contains(w.items, warning) { // two parts of a reply can say the same
				w.items = append(w.items, warning)
			}
		}
		return
	}
	if other.Warning != nil && *other.Warning != "" {
		w.add("LEGACY_WARNING", *other.Warning)
	}
}

func (w *warningSet) fields() WarningFields {
	if len(w.items) == 0 {
		return WarningFields{}
	}
	return WarningFields{
		Warning:  joinWarningMessages(w.items),
		Warnings: append([]Warning(nil), w.items...),
	}
}

// warningFields leaves out the joined text by default. It repeats the warnings, for
// clients that do not read them. Searches decide by response_mode instead.
func (s *Service) warningFields(w *warningSet) WarningFields {
	fields := w.fields()
	if config.IsEconomyProfile(s.cfg.AgentProfile) {
		fields.Warning = nil
	}
	return fields
}

func joinWarningMessages(warnings []Warning) *string {
	if len(warnings) == 0 {
		return nil
	}
	parts := make([]string, len(warnings))
	for i, w := range warnings {
		parts[i] = w.Message
	}
	joined := strings.Join(parts, " ")
	return &joined
}

// appendWarning joins msg onto an existing warning string (legacy helper).
func appendWarning(existing *string, msg string) *string {
	if msg == "" {
		return existing
	}
	if existing == nil || *existing == "" {
		return &msg
	}
	combined := *existing + " " + msg
	return &combined
}
