// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/rokasklive/opengrok-go-mcp/internal/config"
	"github.com/rokasklive/opengrok-go-mcp/internal/cursor"
)

func cursorValue(value *string) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(*value)
}

func validateResponseMode(responseMode string) error {
	if responseMode == "" || responseMode == "full" || responseMode == "compact" {
		return nil
	}

	return &Error{
		Code:    codeInvalidResponseMode,
		Message: fmt.Sprintf("Invalid response_mode %q; valid values: full, compact", responseMode),
	}
}

func (s *Service) resolveResponseMode(requested string) (string, error) {
	mode := strings.TrimSpace(requested)
	if mode == "" {
		if config.IsEconomyProfile(s.cfg.AgentProfile) {
			mode = "compact"
		} else {
			mode = "full"
		}
	}
	if err := validateResponseMode(mode); err != nil {
		return "", err
	}
	return mode, nil
}

func (s *Service) resolveSearchProjects(project string, projects []string, allowAllProjects bool) ([]string, error) {
	if allowAllProjects && project == "" && len(projects) == 0 {
		return []string{}, nil
	}

	resolved, err := s.resolveProjects(project, projects, allowAllProjects)
	if !s.cfg.ProjectRequired && IsCode(err, codeProjectRequired) {
		return []string{}, nil
	}
	return resolved, err
}

func (s *Service) resolveProjects(project string, projects []string, allowAllProjects bool) ([]string, error) {
	switch {
	case project != "":
		if err := s.validateConfiguredProjects([]string{project}); err != nil {
			return nil, err
		}
		return []string{project}, nil
	case len(projects) > 0:
		resolved := make([]string, len(projects))
		copy(resolved, projects)
		if err := s.validateConfiguredProjects(resolved); err != nil {
			return nil, err
		}
		return resolved, nil
	case s.cfg.DefaultProject != "":
		return []string{s.cfg.DefaultProject}, nil
	default:
		return nil, &Error{
			Code:    codeProjectRequired,
			Message: "No project selected. Pass project, or projects for cross-project references. Do not infer it from the local repository name. " + s.knownProjects(),
		}
	}
}

func (s *Service) validateConfiguredProjects(projects []string) error {
	if len(s.cfg.Projects) == 0 {
		return nil
	}

	allowed := map[string]bool{}
	for _, project := range s.cfg.Projects {
		allowed[project] = true
	}
	for _, project := range projects {
		if allowed[project] {
			continue
		}
		defaultHint := ""
		if s.cfg.DefaultProject != "" {
			defaultHint = fmt.Sprintf(" Omit project and projects to use the default project %q.", s.cfg.DefaultProject)
		}
		return &Error{
			Code: codeUnknownProject,
			Message: fmt.Sprintf(
				"Unknown OpenGrok project %q. %s%s The project list is a startup snapshot — restart the server after OpenGrok adds or removes projects.",
				project,
				s.knownProjects(),
				defaultHint,
			),
		}
	}

	return nil
}

// maxProjectsInError caps the project names in an error message.
const maxProjectsInError = 50

// knownProjects lists the projects for an error message. If they do not all fit,
// it says how to list them on this tool surface.
func (s *Service) knownProjects() string {
	projects := s.cfg.Projects
	if len(projects) == 0 {
		return "This server could not find out which projects exist, so ask the user for the name."
	}
	shown := projects[:min(len(projects), maxProjectsInError)]
	known := fmt.Sprintf("Known projects (source=%s): %s", projectSourceLabel(s.cfg.ProjectSource), strings.Join(shown, ", "))
	if len(shown) == len(projects) {
		return known + "."
	}
	known += fmt.Sprintf(" and %d more.", len(projects)-len(shown))
	if !s.cfg.Capabilities.ListProjects {
		return known
	}
	switch s.cfg.ToolSurface {
	case config.ToolSurfaceCompact:
		return known + " List all of them with opengrok_projects, operation=list, and follow next_cursor."
	case config.ToolSurfaceGateway:
		return known + " List all of them with opengrok_call, operation=projects.list and payload={}, and follow next_cursor."
	default:
		return known + " List all of them with list_projects, and follow next_cursor."
	}
}

func projectSourceLabel(source string) string {
	if source == "" {
		return config.ProjectSourceNone
	}
	return source
}

// usesDefaultProject reports whether a request with these fields searches the default project.
func (s *Service) usesDefaultProject(project string, projects []string, allowAllProjects bool) bool {
	return project == "" && len(projects) == 0 && !allowAllProjects && s.cfg.DefaultProject != ""
}

func firstProject(projects []string) string {
	if len(projects) == 0 {
		return ""
	}

	return projects[0]
}

func (s *Service) pageSize(requested int) int {
	size := requested
	if size == 0 {
		size = s.cfg.PageSizeDefault
	}
	if s.cfg.PageSizeMax > 0 && size > s.cfg.PageSizeMax {
		size = s.cfg.PageSizeMax
	}
	if size <= 0 {
		return 20
	}

	return size
}

// raiseHint suggests a higher value for field, unless it is a page_size that is
// already at the maximum.
func (s *Service) raiseHint(field string, value int) string {
	if field == "page_size" && s.cfg.PageSizeMax > 0 && value >= s.cfg.PageSizeMax {
		return ""
	}
	return " Raise " + field + " to see more per call."
}

// warnPageSizeCapped says that pageSize lowered the requested size.
func (s *Service) warnPageSizeCapped(warnings *warningSet, requested int) {
	if limit := s.cfg.PageSizeMax; limit > 0 && requested > limit {
		warnings.add(warnPageSizeCapped, fmt.Sprintf(
			"page_size %d is above the limit of %d, so %d was used. If has_more is true, next_cursor continues.", requested, limit, limit))
	}
}

func (s *Service) includeLinks(value *bool) bool {
	if value != nil {
		return *value
	}
	if config.IsEconomyProfile(s.cfg.AgentProfile) {
		return false
	}

	return s.cfg.IncludeLinksDefault
}

func (s *Service) shouldExpandContext(param *bool) bool {
	if param != nil {
		return *param
	}
	if config.IsEconomyProfile(s.cfg.AgentProfile) {
		return false
	}
	return s.cfg.AutoExpandContext
}

func (s *Service) resolveBudgetTier(budget string) (config.BudgetValues, error) {
	switch strings.ToLower(budget) {
	case "", config.ContextBudgetDefault:
		return config.BudgetValues{
			ContextBefore:      s.cfg.ContextBefore,
			ContextAfter:       s.cfg.ContextAfter,
			MaxExpandedResults: s.cfg.MaxExpandedResults,
			MaxExpandedFiles:   s.cfg.MaxExpandedFiles,
		}, nil
	case config.ContextBudgetMinimal:
		return s.cfg.BudgetTiers.Minimal, nil
	case config.ContextBudgetMaximal:
		return s.cfg.BudgetTiers.Maximal, nil
	default:
		return config.BudgetValues{}, &Error{
			Code: codeInvalidContextBudget,
			Message: fmt.Sprintf(
				"Invalid context_budget %q; valid values: %s, %s, %s",
				budget,
				config.ContextBudgetMinimal,
				config.ContextBudgetDefault,
				config.ContextBudgetMaximal,
			),
		}
	}
}

// nextCursor mints the cursor for the following page, or nil when this page is
// the last. windowExhausted reports whether every line in the current file
// window was returned; when it is false there are more lines to serve from the
// same window, so a cursor is required even if the file offset is at the end.
func (s *Service) nextCursor(state cursor.State, totalHits int, windowExhausted bool) (*string, error) {
	if windowExhausted && state.Offset >= totalHits {
		return nil, nil
	}

	value, err := cursor.Encode(s.cursorScope, state)
	if err != nil {
		return nil, err
	}

	return &value, nil
}

func displayTitle(filePath string, lineNumber int) string {
	if lineNumber <= 0 {
		return path.Base(filePath)
	}
	return path.Base(filePath) + ":" + strconv.Itoa(lineNumber)
}

// sourceCitation is the citation of a file. By default it is only the URL, because the
// response has the path and the line already.
func (s *Service) sourceCitation(title, url string, line int) Citation {
	if config.IsEconomyProfile(s.cfg.AgentProfile) {
		return Citation{URL: url}
	}
	return citation(title, url, line)
}

func citation(title string, url string, line int) Citation {
	c := Citation{
		Title: title,
		URL:   url,
		Line:  line,
	}
	if url != "" {
		text := title
		if text == "" {
			text = url
		}
		c.Markdown = "[" + text + "](" + url + ")"
	}
	return c
}

func invalidCursorError() error {
	return &Error{
		Code:       codeInvalidCursor,
		Message:    "Invalid cursor.",
		Suggestion: "Repeat all other arguments of the call that returned this next_cursor, or leave out cursor to start again. A cursor also becomes invalid when the server is updated or the index changes.",
	}
}
