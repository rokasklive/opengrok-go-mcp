// SPDX-License-Identifier: Apache-2.0

package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/rokasklive/opengrok-go-mcp/internal/opengrok"
)

const (
	// annotationTimeout leaves time for the rest of the read within the
	// default HTTP write timeout.
	annotationTimeout = 5 * time.Second
	// maxSummaryLength caps the first line of a commit message, in characters.
	maxSummaryLength = 120
)

var (
	// OpenGrok describes the commit of a line as text:
	// "changeset: ...\nsummary: ...\nuser: ...\ndate: Thu Jan 01 10:00:00 UTC 2026".
	annotationSummary = regexp.MustCompile(`(?m)^summary: (.*)$`)
	annotationDate    = regexp.MustCompile(`\ndate: ([^\n]+)\s*$`)

	emailInBrackets = regexp.MustCompile(`\s*<[^<>\s]+@[^<>\s]+>`)
	// Trailers such as "Co-Authored-By: Ada ada@example.com" name authors too, and
	// so does the "user:" line of the commits that OpenGrok describes.
	emailInTrailer = regexp.MustCompile(`(?mi)^((?:[a-z-]+-by|user):.*?)[ \t]*[(<]?[^\s()<>]+@[^\s()<>]+[)>]?[ \t]*$`)
	// An author field has no other use for a word with an @ inside.
	emailInAuthor = regexp.MustCompile(`\S+@\S+`)
)

// annotate adds the revisions that last changed the lines in output. A failure
// adds a warning, because the file itself was read.
func (s *Service) annotate(ctx context.Context, output *FileContextOutput) {
	warnings := newWarningSet()
	defer func() { output.WarningFields = s.warningFields(warnings) }()

	ctx, cancel := context.WithTimeout(opengrok.BackgroundRead(ctx), annotationTimeout)
	defer cancel()
	lines, err := s.backend.Annotation(ctx, output.Project, output.FilePath)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		warnings.add(warnNoAnnotations, fmt.Sprintf(
			"OpenGrok did not return blame data within %s, so annotations are missing. The content is complete. A later call may succeed.", annotationTimeout))
		return
	case err != nil:
		warnings.add(warnNoAnnotations, "OpenGrok could not return blame data for this file, so annotations are missing. The content is complete.")
		return
	case len(lines) < output.StartLine:
		warnings.add(warnNoAnnotations, "OpenGrok has no blame data for these lines, so annotations are missing. The file may not be under version control.")
		return
	}

	index := map[string]int{}
	first, last := 0, 0 // the current run of lines with one revision
	addRun := func() {
		a := &output.Annotations[index[lines[first-1].Revision]]
		if a.Lines != "" {
			a.Lines += ","
		}
		a.Lines += fmt.Sprint(first)
		if last > first {
			a.Lines += fmt.Sprintf("-%d", last)
		}
	}
	for n := output.StartLine; n <= min(output.EndLine, len(lines)); n++ {
		line := lines[n-1]
		if first > 0 && line.Revision == lines[first-1].Revision {
			last = n
			continue
		}
		if first > 0 {
			addRun()
		}
		first, last = n, n
		if _, ok := index[line.Revision]; !ok {
			index[line.Revision] = len(output.Annotations)
			output.Annotations = append(output.Annotations, lineAnnotation(line))
		}
	}
	addRun()
	*output.AnnotationsAvailable = true
	if len(lines) < output.EndLine {
		warnings.add(warnNoAnnotations, fmt.Sprintf(
			"OpenGrok has blame data only up to line %d, so annotations for the lines after it are missing. The content is complete.", len(lines)))
	}
}

func lineAnnotation(line opengrok.AnnotatedLine) LineAnnotation {
	a := LineAnnotation{Revision: line.Revision, Author: authorName(line.Author)}
	if m := annotationSummary.FindStringSubmatch(line.Description); m != nil {
		a.Summary, _ = shorten(withoutEmails(m[1]), maxSummaryLength)
	}
	if m := annotationDate.FindStringSubmatch(line.Description); m != nil {
		// Go cannot resolve every zone name, so only the day is certain.
		if t, err := time.Parse("Mon Jan 02 15:04:05 MST 2006", strings.TrimSpace(m[1])); err == nil {
			a.Date = t.Format(time.DateOnly)
		}
	}
	return a
}

// authorName returns the author without the email address, or the part before the
// @ if there is nothing else.
func authorName(author string) string {
	if name := strings.TrimSpace(emailInAuthor.ReplaceAllString(author, "")); name != "" {
		return name
	}
	name, _, _ := strings.Cut(strings.Trim(author, " <>()"), "@")
	return name
}

// withoutEmails removes the addresses of authors, as in "Ada <ada@example.com>"
// or a Co-Authored-By trailer. Other addresses are part of what the text says.
func withoutEmails(text string) string {
	return emailInTrailer.ReplaceAllString(emailInBrackets.ReplaceAllString(text, ""), "$1")
}

// shorten cuts text to limit characters and reports whether it did.
func shorten(text string, limit int) (string, bool) {
	runes := []rune(text)
	if len(runes) <= limit {
		return text, false
	}
	return strings.TrimSpace(string(runes[:limit])) + "…", true
}
