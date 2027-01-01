// SPDX-License-Identifier: Apache-2.0

package links

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var gitHash = regexp.MustCompile(`^[0-9a-f]{40}$`)

// FileLinks contains browser and MCP resource links for an OpenGrok file.
type FileLinks struct {
	DisplayURL  string
	RawURL      *string
	ResourceURI string
}

// Builder builds OpenGrok browser URLs and MCP resource URIs.
type Builder struct {
	webBaseURL    string
	enableRawLink bool
	resourceRoot  func() string // nil means opengrok://
}

// NewBuilder returns a Builder with a normalized web base URL.
func NewBuilder(webBaseURL string, enableRawLink bool) Builder {
	return Builder{
		webBaseURL:    strings.TrimRight(webBaseURL, "/"),
		enableRawLink: enableRawLink,
	}
}

// WithResourceRoot returns a Builder whose resource URIs start with what root
// returns. It is asked each time, because the name of a saved server can change.
func (b Builder) WithResourceRoot(root func() string) Builder {
	b.resourceRoot = root
	return b
}

func (b Builder) root() string {
	if b.resourceRoot == nil {
		return "opengrok://"
	}
	return b.resourceRoot()
}

// File builds links for a file in an OpenGrok project.
func (b Builder) File(project string, filePath string, lineNumber int) FileLinks {
	escapedProject := url.PathEscape(project)
	escapedFilePath := escapePathSegments(filePath)

	displayURL := b.webBaseURL + "/xref/" + escapedProject + "/" + escapedFilePath
	resourceURI := b.root() + "project/" + escapedProject + "/files/" + escapedFilePath
	if lineNumber > 0 {
		line := strconv.Itoa(lineNumber)
		displayURL += "#" + line
		resourceURI += "#L" + line
	}

	var rawURL *string
	if b.enableRawLink {
		value := b.webBaseURL + "/raw/" + escapedProject + "/" + escapedFilePath
		rawURL = &value
	}

	return FileLinks{
		DisplayURL:  displayURL,
		RawURL:      rawURL,
		ResourceURI: resourceURI,
	}
}

// AtRevision returns the address of a file, which has no line, as a commit left it.
func AtRevision(fileURL, revision string) string {
	return fileURL + "?r=" + url.QueryEscape(shortRevision(revision))
}

// Diff builds the address of the change that a commit made to a file. previous is
// the commit that changed the file before it.
func (b Builder) Diff(project, filePath, previous, revision string) string {
	at := func(revision string) string {
		return strings.ReplaceAll(url.QueryEscape("/"+project+"/"+filePath+"@"+shortRevision(revision)), "%2F", "/")
	}
	return b.webBaseURL + "/diff/" + url.PathEscape(project) + "/" + escapePathSegments(filePath) +
		"?r1=" + at(previous) + "&r2=" + at(revision)
}

// shortRevision shortens a Git hash, as OpenGrok does in commit searches.
func shortRevision(revision string) string {
	if gitHash.MatchString(revision) {
		return revision[:12]
	}
	return revision
}

// Project builds an MCP resource URI for an OpenGrok project.
func (b Builder) Project(project string) string {
	return b.root() + "project/" + url.PathEscape(project)
}

// Search builds a browser URL for an OpenGrok search.
func (b Builder) Search(project string, mode string, query string) string {
	values := url.Values{}
	values.Set(searchParam(mode), query)
	values.Set("project", project)

	return b.webBaseURL + "/search?" + values.Encode()
}

func escapePathSegments(filePath string) string {
	segments := strings.Split(filePath, "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}

	return strings.Join(segments, "/")
}

func searchParam(mode string) string {
	switch mode {
	case "definition":
		return "def"
	case "reference":
		return "symbol"
	case "path":
		return "path"
	case "history":
		return "hist"
	default:
		return "full"
	}
}
