// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/rokasklive/opengrok-go-mcp/internal/cursor"
	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

// A project overview needs one request per directory, so it reads a limited
// number of them for a limited time.
const (
	maxOverviewDirs = 200
	overviewTimeout = 5 * time.Second
	// maxTopEntries caps top_dirs and top_files each.
	maxTopEntries = 50
)

func (s *Service) ListProjects(ctx context.Context, input ListProjectsInput) (ListProjectsOutput, error) {
	// The project list is a startup snapshot and needs no request, so without
	// this the agent's usual first call would not learn the login was rejected.
	if err := s.authRejection(); err != nil {
		return ListProjectsOutput{}, err
	}
	offset := 0
	pageSize := projectsPageSize

	if input.Cursor != nil && *input.Cursor != "" {
		state, err := cursor.DecodeProjects(s.cursorScope, *input.Cursor)
		if err != nil {
			return ListProjectsOutput{}, invalidCursorError()
		}
		offset = state.Offset
		// Only this function mints projects cursors, always with
		// projectsPageSize. Cursors are unsigned on stdio by default, so cap a
		// forged page_size: near MaxInt it overflows offset+pageSize below and
		// panics the slice.
		pageSize = min(state.PageSize, projectsPageSize)
	}

	allProjects := s.cfg.Projects
	if len(allProjects) == 0 && s.cfg.DefaultProject != "" {
		allProjects = []string{s.cfg.DefaultProject}
	}

	total := len(allProjects)
	if offset > total {
		offset = total
	}
	end := min(offset+pageSize, total)
	page := allProjects[offset:end]

	items := make([]ProjectItem, 0, len(page))
	for _, project := range page {
		items = append(items, ProjectItem{
			Project:     project,
			Title:       project,
			Description: "Indexed OpenGrok project",
			ProjectURL:  s.links.Search(project, defaultSearchMode, ""),
			ResourceURI: s.links.Project(project),
		})
	}

	warnings := newWarningSet()
	if total <= maxDatedProjects {
		s.addNewestCommits(ctx, items)
		s.warnNoDates(warnings, items)
	}

	var nextCursor *string
	if offset+pageSize < total {
		encoded, err := cursor.EncodeProjects(s.cursorScope, cursor.ProjectsState{
			Offset:   offset + pageSize,
			PageSize: pageSize,
		})
		if err != nil {
			return ListProjectsOutput{}, fmt.Errorf("projects cursor: %w", err)
		}
		nextCursor = &encoded
	}

	indexed := s.indexTime(ctx)
	if old := oldCopies(items, indexed); len(old) > 0 {
		warnings.add(warnOldProjectCopy, fmt.Sprintf(
			"The newest commit in the copy of %s is more than %d days older than the index. Later changes, if any, are missing from results. OpenGrok does not say whether there are any.",
			strings.Join(old, ", "), int(oldCopyAge.Hours()/24)))
	}
	return ListProjectsOutput{
		Projects:          items,
		TotalProjects:     total,
		NextCursor:        nextCursor,
		CatalogSource:     projectSourceLabel(s.cfg.ProjectSource),
		CatalogIsSnapshot: true,
		IndexUpdatedAt:    indexed,
		WarningFields:     s.warningFields(warnings),
	}, nil
}

func (s *Service) ListFiles(ctx context.Context, input ListFilesInput) (ListFilesOutput, error) {
	projects, err := s.resolveProjects(input.Project, nil, false)
	if err != nil {
		return ListFilesOutput{}, err
	}
	project := projects[0]
	dir := strings.Trim(path.Clean(input.Path), "/")
	if dir == "." {
		dir = ""
	}

	offset := 0
	pageSize := filePageSize
	if input.PageSize > 0 {
		pageSize = input.PageSize
	}
	if s.cfg.PageSizeMax > 0 && pageSize > s.cfg.PageSizeMax {
		pageSize = s.cfg.PageSizeMax
	}

	if input.Cursor != nil && *input.Cursor != "" {
		state, err := cursor.DecodeFileList(s.cursorScope, *input.Cursor)
		if err != nil {
			return ListFilesOutput{}, invalidCursorError()
		}
		if state.Project != project || state.Path != dir {
			return ListFilesOutput{}, invalidCursorError()
		}
		offset = state.Offset
		pageSize = state.PageSize
		if s.cfg.PageSizeMax > 0 && pageSize > s.cfg.PageSizeMax {
			pageSize = s.cfg.PageSizeMax
		}
	}

	entries, truncated, err := listFilesWithMetadata(ctx, s.backend, project, dir)
	if err != nil {
		return ListFilesOutput{}, fmt.Errorf("list files: %w", err)
	}

	filtered := make([]opengrok.FileEntry, 0, len(entries))
	for _, entry := range entries {
		if dir == "" || strings.HasPrefix(entry.Path, dir+"/") || entry.Path == dir {
			filtered = append(filtered, entry)
		}
	}

	if input.Kind != nil {
		kind := *input.Kind
		switch kind {
		case "file":
			fileFiltered := make([]opengrok.FileEntry, 0, len(filtered))
			for _, entry := range filtered {
				if !entry.IsDirectory {
					fileFiltered = append(fileFiltered, entry)
				}
			}
			filtered = fileFiltered
		case "directory":
			dirFiltered := make([]opengrok.FileEntry, 0, len(filtered))
			for _, entry := range filtered {
				if entry.IsDirectory {
					dirFiltered = append(dirFiltered, entry)
				}
			}
			filtered = dirFiltered
		case "both":
			// keep all
		default:
			return ListFilesOutput{}, &Error{
				Code:    "INVALID_KIND",
				Message: fmt.Sprintf("Invalid kind %q; valid values: file, directory, both", kind),
			}
		}
	}

	total := len(filtered)
	if offset > total {
		offset = total
	}
	end := min(offset+pageSize, total)
	page := filtered[offset:end]

	includeLinks := s.includeLinks(input.IncludeLinks)

	files := make([]FileItem, 0, len(page))
	for _, entry := range page {
		fileLinks := s.links.File(project, entry.Path, 0)
		item := FileItem{
			Project:     project,
			Path:        entry.Path,
			Name:        path.Base(entry.Path),
			IsDirectory: entry.IsDirectory,
			NumLines:    entry.NumLines,
			Loc:         entry.Loc,
			Size:        entry.Size,
			Description: withoutEmails(entry.Description),
			ResourceURI: fileLinks.ResourceURI,
		}
		if includeLinks {
			item.DisplayURL = fileLinks.DisplayURL
		}
		files = append(files, item)
	}

	var nextCursor *string
	if offset+pageSize < total {
		encoded, err := cursor.EncodeFileList(s.cursorScope, cursor.FileListState{
			Project:  project,
			Path:     dir,
			Offset:   offset + pageSize,
			PageSize: pageSize,
		})
		if err != nil {
			return ListFilesOutput{}, fmt.Errorf("file list cursor: %w", err)
		}
		nextCursor = &encoded
	}

	warnings := newWarningSet()
	if input.Cursor == nil || *input.Cursor == "" {
		s.warnPageSizeCapped(warnings, input.PageSize)
	}
	if truncated {
		warnings.add(warnFileListTruncated, "OpenGrok file listing was truncated at 5,000 entries; total_hits and available pages are incomplete.")
	}

	return ListFilesOutput{
		Project:       project,
		Path:          dir,
		Files:         files,
		Pagination:    newPagination(offset, pageSize, total, len(files), nextCursor),
		Truncated:     truncated,
		WarningFields: s.warningFields(warnings),
	}, nil
}

// entrySummary returns the first line of the commit message in the description of an
// entry. Some versions of OpenGrok send the message alone, others as in annotationSummary,
// starting with the changeset.
func entrySummary(description string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(description), "\n")
	if m := annotationSummary.FindStringSubmatch(description); m != nil && strings.HasPrefix(description, "changeset: ") {
		line = m[1]
	}
	line = strings.TrimSpace(withoutEmails(line))
	if _, long := shorten(line, maxSummaryLength); long {
		line, _ = shorten(line, maxSummaryLength-1) // and …
	}
	return line
}

func (s *Service) GetProjectOverview(ctx context.Context, input ProjectOverviewInput) (ProjectOverviewOutput, error) {
	projects, err := s.resolveProjects(input.Project, nil, false)
	if err != nil {
		return ProjectOverviewOutput{}, err
	}
	project := projects[0]

	root, truncated, err := listFilesWithMetadata(ctx, s.backend, project, "")
	if err != nil {
		return ProjectOverviewOutput{}, fmt.Errorf("project overview: %w", err)
	}
	nested, unread, nestedTruncated := s.listNested(ctx, project, root)
	if err := ctx.Err(); err != nil {
		return ProjectOverviewOutput{}, fmt.Errorf("project overview: %w", err)
	}
	truncated = truncated || nestedTruncated

	var topFilesEntries, topDirsEntries []opengrok.FileEntry
	for _, entry := range root {
		if entry.IsDirectory {
			topDirsEntries = append(topDirsEntries, entry)
		} else {
			topFilesEntries = append(topFilesEntries, entry)
		}
	}

	var totalFiles, totalDirs, totalLines int
	type langAgg struct {
		files int
		lines int
	}
	langStats := make(map[string]langAgg)
	for _, entry := range slices.Concat(root, nested) {
		if entry.IsDirectory {
			totalDirs++
			continue
		}
		totalFiles++
		totalLines += entry.NumLines
		lang := detectLanguage(entry.Path)
		agg := langStats[lang]
		agg.files++
		agg.lines += entry.NumLines
		langStats[lang] = agg
	}

	languages := make([]LanguageStat, 0, len(langStats))
	for lang, agg := range langStats {
		var percent float64
		if totalLines > 0 {
			percent = float64(agg.lines) / float64(totalLines) * 100
		}
		languages = append(languages, LanguageStat{
			Language: lang,
			Files:    agg.files,
			Lines:    agg.lines,
			Percent:  percent,
		})
	}

	sort.Slice(languages, func(i, j int) bool {
		if languages[i].Percent != languages[j].Percent {
			return languages[i].Percent > languages[j].Percent
		}
		return languages[i].Language < languages[j].Language
	})

	warnings := newWarningSet()
	if truncated {
		warnings.add(warnFileListTruncated, "A directory listing was truncated at 5,000 entries; project overview counts and language statistics are incomplete.")
	}
	if unread > 0 {
		warnings.add(warnFileListTruncated, fmt.Sprintf(
			"%d of the %d directories found were not read. An overview reads at most %d directories below the root, for at most %s, and skips those that fail. total_files, total_dirs and languages are minimums that leave out their contents.",
			unread, totalDirs, maxOverviewDirs, overviewTimeout))
	}
	if omitted := max(len(topDirsEntries)-maxTopEntries, 0) + max(len(topFilesEntries)-maxTopEntries, 0); omitted > 0 {
		warnings.add(warnFileListTruncated, fmt.Sprintf(
			"top_dirs and top_files hold at most %d entries each and leave out %d. The counts include them. List the files of the project root for all of them.",
			maxTopEntries, omitted))
		topDirsEntries = topDirsEntries[:min(len(topDirsEntries), maxTopEntries)]
		topFilesEntries = topFilesEntries[:min(len(topFilesEntries), maxTopEntries)]
	}

	topFiles := make([]FileItem, 0, len(topFilesEntries))
	for _, f := range topFilesEntries {
		topFiles = append(topFiles, FileItem{
			Project:     project,
			Path:        f.Path,
			Name:        path.Base(f.Path),
			IsDirectory: f.IsDirectory,
			NumLines:    f.NumLines,
			Loc:         f.Loc,
			Size:        f.Size,
			Description: entrySummary(f.Description),
			ResourceURI: s.links.File(project, f.Path, 0).ResourceURI,
		})
	}

	topDirs := make([]FileItem, 0, len(topDirsEntries))
	for _, d := range topDirsEntries {
		topDirs = append(topDirs, FileItem{
			Project:     project,
			Path:        d.Path,
			Name:        path.Base(d.Path),
			IsDirectory: true,
			NumLines:    d.NumLines,
			Loc:         d.Loc,
			Size:        d.Size,
			Description: entrySummary(d.Description),
			ResourceURI: s.links.File(project, d.Path, 0).ResourceURI,
		})
	}

	incomplete := len(warnings.items) > 0
	newest, noHistory := s.newestCommit(ctx, project, time.Now().Add(indexTimeTimeout))
	s.warnNoDates(warnings, []ProjectItem{{Project: project, NewestCommitAt: newest, noHistory: noHistory}})

	return ProjectOverviewOutput{
		Project:        project,
		NewestCommitAt: newest,
		TotalFiles:     totalFiles,
		TotalDirs:      totalDirs,
		TopDirs:        topDirs,
		TopFiles:       topFiles,
		Description:    fmt.Sprintf("Project %s overview", project),
		Truncated:      incomplete,
		WarningFields:  s.warningFields(warnings),
		Languages:      languages,
	}, nil
}

// listNested lists the directories below root level by level, so that a limit
// leaves out the deepest ones. It returns their entries and how many of the
// directories found were not read.
func (s *Service) listNested(ctx context.Context, project string, root []opengrok.FileEntry) (nested []opengrok.FileEntry, unread int, truncated bool) {
	ctx, cancel := context.WithTimeout(opengrok.BackgroundRead(ctx), overviewTimeout)
	defer cancel()

	type listing struct {
		entries   []opengrok.FileEntry
		truncated bool
		err       error
	}
	left := maxOverviewDirs
	for level := root; len(level) > 0; {
		var dirs []string
		for _, entry := range level {
			if entry.IsDirectory {
				dirs = append(dirs, entry.Path)
			}
		}
		take := min(len(dirs), left)
		unread += len(dirs) - take
		left -= take

		listings := make([]listing, take)
		s.fetchEach(take, func(i int) {
			l := &listings[i]
			if l.err = ctx.Err(); l.err == nil {
				l.entries, l.truncated, l.err = listFilesWithMetadata(ctx, s.backend, project, dirs[i])
			}
		})

		level = nil
		for _, l := range listings {
			if l.err != nil {
				unread++
				continue
			}
			truncated = truncated || l.truncated
			level = append(level, l.entries...)
		}
		nested = append(nested, level...)
	}
	return nested, unread, truncated
}

func detectLanguage(filePath string) string {
	ext := strings.ToLower(path.Ext(filePath))
	base := strings.ToLower(path.Base(filePath))

	switch ext {
	case ".go":
		return "Go"
	case ".java":
		return "Java"
	case ".py":
		return "Python"
	case ".js", ".ts", ".tsx":
		return "JavaScript/TypeScript"
	case ".c", ".h":
		return "C"
	case ".cpp", ".cc", ".hpp":
		return "C++"
	case ".rs":
		return "Rust"
	case ".rb":
		return "Ruby"
	case ".php":
		return "PHP"
	case ".swift":
		return "Swift"
	case ".kt":
		return "Kotlin"
	case ".scala":
		return "Scala"
	case ".md", ".markdown":
		return "Markdown"
	case ".yaml", ".yml":
		return "YAML"
	case ".json":
		return "JSON"
	case ".xml":
		return "XML"
	case ".sh", ".bash":
		return "Shell"
	case ".html", ".htm":
		return "HTML"
	case ".css", ".scss", ".less":
		return "CSS"
	case ".sql":
		return "SQL"
	case ".proto":
		return "Protobuf"
	case ".dockerfile":
		return "Dockerfile"
	case ".tf":
		return "Terraform"
	case ".makefile", ".mk":
		return "Makefile"
	default:
		if base == "dockerfile" {
			return "Dockerfile"
		}
		if base == "makefile" {
			return "Makefile"
		}
		return "Other"
	}
}
