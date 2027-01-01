// SPDX-License-Identifier: Apache-2.0

package login

import (
	"crypto/rand"
	"crypto/subtle"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Site has several pages below one secret address on this computer. It closes
// after a time without requests.
type Site struct {
	URL  string        // address of the first page, which ends with a slash
	Done chan struct{} // closed when the site is

	code   string
	idle   time.Duration
	timer  *time.Timer
	server *http.Server
	once   sync.Once
}

// OpenSite serves handler, which gets only requests with the right code, without
// the part up to the code in the path.
func OpenSite(idle time.Duration, handler func(*Site) http.Handler) (*Site, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &Site{Done: make(chan struct{}), code: rand.Text(), idle: idle}
	pages := handler(s)
	ready := make(chan struct{})
	var base string
	base, s.server = serveLocal(listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-ready
		s.serve(w, r, pages)
	}))
	s.URL = base + "/servers/" + s.code + "/"
	s.timer = time.AfterFunc(time.Hour, s.Close) // Close needs the timer and the server
	s.Extend()
	close(ready)
	return s, nil
}

// Extend keeps the site open for another while.
func (s *Site) Extend() { s.timer.Reset(s.idle) }

// Close stops the site after the running requests.
func (s *Site) Close() {
	s.once.Do(func() {
		s.timer.Stop()
		close(s.Done)
		shutDown(s.server)
	})
}

func (s *Site) serve(w http.ResponseWriter, r *http.Request, pages http.Handler) {
	if servePicture(w, r) {
		return
	}
	code, rest, found := strings.Cut(strings.TrimPrefix(r.URL.Path, "/servers/"), "/")
	if !found || subtle.ConstantTimeCompare([]byte(code), []byte(s.code)) != 1 {
		RenderServers(w, http.StatusNotFound, ServersPage{View: "gone"})
		return
	}
	select {
	case <-s.Done: // a request on a connection that was open before
		RenderServers(w, http.StatusNotFound, ServersPage{View: "gone"})
		return
	default:
	}
	// The time starts when the last answer is done: a test or the window of the
	// credential store can take long.
	s.timer.Stop()
	defer s.Extend()
	if http.NewCrossOriginProtection().Check(r) != nil {
		http.Error(w, "this form was sent by another website", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFormSize)
	r.URL.Path = "/" + rest
	pages.ServeHTTP(w, r)
}

// ServersPage is what one of the pages for saved servers shows.
type ServersPage struct {
	View     string // list, form, login, remove, closed, added or gone
	Notice   string // shown only for a moment
	Error    string
	Warnings []string
	Servers  []ServerRow
	Full     bool // no more servers can be added
	Leftover int  // logins that could not be deleted
	First    bool // the page can only add the first server

	Server     ServerForm
	AskLogin   bool
	LoginStep  bool   // only the login is missing
	Method     string // of the login: password or token
	User       string // entered before
	OpenGrok   string // address that gets the login
	FormIsOpen bool   // the settings that few need
	Offer      string // field of the check to leave out, after it failed: insecure or legacy
}

// ServerRow is one server in the list.
type ServerRow struct {
	ID, Seen, Name, Address, Project, Login string
	Status, Details                         string // of the last test
	Tested, Works, NeedsLogin               bool
	HasLogin, HasHTTPLogin, Insecure        bool
	Projects                                int    // found by the last test
	Refused                                 string // what OpenGrok does not allow
}

// ServerForm has the fields of the form for one server. Seen tells if the server
// changed since the form was shown.
type ServerForm struct {
	ID, Seen, Name, Address, WebAddress, Project, CAFile string
	LegacyTLS, Insecure                                  bool
	For                                                  string // what the login is entered for
}

// Scene returns what is around the card of the page.
func (p ServersPage) Scene() scene {
	return scene{last: p.View == "closed" || p.View == "added"}
}

// FocusLogin puts the cursor into the login, also below a problem with it, but
// not past a warning.
func (p ServersPage) FocusLogin() bool {
	return len(p.Warnings) == 0 && (p.LoginStep || p.View == "login" && p.Error == "")
}

// Title is read first by a screen reader, so it has the outcome.
func (p ServersPage) Title() string {
	title := map[string]string{
		"list": "OpenGrok servers", "login": "Log in to " + p.Server.Name, "remove": "Remove " + p.Server.Name,
		"closed": "Closed", "added": "Server added", "gone": "This link does not work any more",
	}[p.View]
	if p.View == "form" {
		title = "Add a server"
		if p.Server.ID != "" {
			title = "Edit the server"
		}
		if p.LoginStep {
			title = "Log in to " + p.Server.Name
		}
	}
	if p.View == "list" && p.Notice != "" {
		title = p.Notice + " " + title
	}
	if p.Error != "" {
		title = "Problem: " + title
	}
	return title
}

// RenderServers writes one of the pages for saved servers.
func RenderServers(w http.ResponseWriter, status int, page ServersPage) {
	renderTemplate(w, status, "servers.html", page)
}
