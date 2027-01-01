// SPDX-License-Identifier: Apache-2.0

package login

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"errors"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// LinkLifetime is how long a link works after it was last given out.
	LinkLifetime = 15 * time.Minute
	// maxFailures ends a link, because failed logins can lock the account.
	maxFailures = 5
	maxFormSize = 16 << 10
)

// Remember says if the page can save the login.
type Remember int

const (
	RememberAsk    Remember = iota // the user decides
	RememberAlways                 // the user already decided
	RememberNever                  // there is no credential store
)

// Page is a web page that asks the user for the OpenGrok login. It exists only
// while a link to it is open.
type Page struct {
	OpenGrok string   // address or addresses that get the login
	Warnings []string // shown above the form
	Remember func() Remember
	// Submit tries the login. An error is shown with the form, and a note on
	// the last page. Neither may contain the login.
	Submit func(header string, remember bool) (note string, err error)
	// PublicURL is set if another server handles requests for the page. Without
	// it the page listens on the loopback address.
	PublicURL string

	submitting sync.Mutex // one login at a time
	mu         sync.Mutex
	link       *link
}

type link struct {
	url, code string
	failures  int
	done      chan struct{}
	timer     *time.Timer
	server    *http.Server // nil with PublicURL
}

// Open returns the link for the user and a channel that is closed when it
// stops working. Until then every call returns the same link and extends it.
func (p *Page) Open() (address string, done <-chan struct{}, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.link != nil {
		p.link.timer.Reset(LinkLifetime)
		return p.link.url, p.link.done, nil
	}

	opened := &link{code: rand.Text(), done: make(chan struct{})}
	base := strings.TrimRight(p.PublicURL, "/")
	if base == "" {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return "", nil, err
		}
		base, opened.server = serveLocal(listener, p)
	}
	opened.url = base + "/login/" + opened.code
	opened.timer = time.AfterFunc(LinkLifetime, func() {
		p.submitting.Lock() // a login that is being tried may still finish
		defer p.submitting.Unlock()
		p.close(opened)
	})
	p.link = opened
	return opened.url, opened.done, nil
}

// Expire ends the link, because the login would be for something that changed.
func (p *Page) Expire() {
	if p == nil {
		return
	}
	p.mu.Lock()
	open := p.link
	p.mu.Unlock()
	if open != nil {
		p.close(open)
	}
}

// close ends the link, if it is still the open one.
func (p *Page) close(closing *link) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.link != closing {
		return
	}
	p.link = nil
	closing.timer.Stop()
	close(closing.done)
	if closing.server != nil {
		shutDown(closing.server)
	}
}

// serveLocal answers requests on a loopback listener until the server is shut down.
func serveLocal(listener net.Listener, handler http.Handler) (base string, server *http.Server) {
	server = &http.Server{
		Handler:           onlyHost(listener.Addr().String(), handler),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
	}
	go func() { _ = server.Serve(listener) }()
	return "http://" + listener.Addr().String(), server
}

// shutDown waits for running requests in the background, because one of them
// can be the caller.
func shutDown(server *http.Server) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_ = server.Shutdown(ctx)
	}()
}

// onlyHost refuses requests under another name, which a website can point at
// the loopback address.
func onlyHost(host string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host {
			http.Error(w, "unknown host", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

var (
	//go:embed *.html
	pageHTML embed.FS
	//go:embed page.js
	pageScript string
	//go:embed art/*.webp
	pageArt embed.FS

	pageTemplate = template.Must(template.ParseFS(pageHTML, "*.html"))
	// The policy allows only this script, and nothing it could send data with.
	pagePolicy = "default-src 'none'; style-src 'unsafe-inline'; img-src 'self' data:; script-src 'sha256-" + scriptHash() +
		"'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"
)

func scriptHash() string {
	sum := sha256.Sum256([]byte(pageScript))
	return base64.StdEncoding.EncodeToString(sum[:])
}

type pageData struct {
	OpenGrok string
	Warnings []string
	Error    string
	Note     string
	Form     bool
	Done     bool
	Remember Remember
	User     string // entered before, like Ticked
	Method   string // of the login: password or token
	Ticked   bool
}

// FocusLogin is false if there is a message to read first.
func (d pageData) FocusLogin() bool { return d.Error == "" && len(d.Warnings) == 0 }

// Scene returns what is around the card of the page.
func (d pageData) Scene() scene { return scene{last: d.OpenGrok != "" && !d.Form} }

// scene is the moving picture behind a page. After the last page the server
// stops, so that one has the pictures in it.
type scene struct{ last bool }

// Script is not escaped, because the policy has the hash of these exact bytes.
func (scene) Script() template.HTML { return template.HTML("<script>" + pageScript + "</script>") }

// Picture returns the address of a picture.
func (s scene) Picture(name string) (template.URL, error) {
	name += ".webp"
	if !s.last {
		return template.URL(name), nil
	}
	art, err := pageArt.ReadFile("art/" + name)
	return template.URL("data:image/webp;base64," + base64.StdEncoding.EncodeToString(art)), err
}

func (d pageData) Ask() bool   { return d.Remember == RememberAsk }
func (d pageData) Never() bool { return d.Remember == RememberNever }

// ServeHTTP handles /login/<code>. A proxy may have cut a prefix before that.
func (p *Page) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if servePicture(w, r) {
		return
	}
	open := p.find(path.Base(r.URL.Path))
	if open == nil {
		render(w, http.StatusNotFound, pageData{})
		return
	}
	data := pageData{OpenGrok: p.OpenGrok, Warnings: p.Warnings, Form: true, Remember: p.Remember()}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		render(w, http.StatusOK, data)
	case http.MethodPost:
		if !p.sameOrigin(r) {
			http.Error(w, "this form was sent by another website", http.StatusForbidden)
			return
		}
		p.submit(w, r, open, data)
	default:
		w.Header().Set("Allow", "GET, HEAD, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// servePicture sets the headers of every page, and answers a request for one of
// the pictures.
func servePicture(w http.ResponseWriter, r *http.Request) bool {
	header := w.Header()
	header.Set("Content-Type", "text/html; charset=utf-8")
	header.Set("Cache-Control", "no-store")
	header.Set("Content-Security-Policy", pagePolicy)
	header.Set("X-Content-Type-Options", "nosniff")
	// Without a referrer, browsers also hide the origin that sameOrigin checks.
	header.Set("Referrer-Policy", "same-origin")

	art, err := pageArt.ReadFile("art/" + path.Base(r.URL.Path))
	if err != nil {
		return false
	}
	header.Set("Content-Type", "image/webp")
	header.Set("Cache-Control", "private, max-age=3600")
	header.Set("Content-Length", strconv.Itoa(len(art)))
	_, _ = w.Write(art)
	return true
}

// ServePages lets the page that has the code in the link answer the request.
func ServePages(w http.ResponseWriter, r *http.Request, pages []*Page) {
	for _, page := range pages {
		if page.find(path.Base(r.URL.Path)) != nil {
			page.ServeHTTP(w, r)
			return
		}
	}
	new(Page).ServeHTTP(w, r) // a picture, or a link that does not work any more
}

func (p *Page) find(code string) *link {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.link == nil || subtle.ConstantTimeCompare([]byte(code), []byte(p.link.code)) != 1 {
		return nil
	}
	return p.link
}

func (p *Page) sameOrigin(r *http.Request) bool {
	protection := http.NewCrossOriginProtection()
	if public, err := url.Parse(p.PublicURL); err == nil && public.Host != "" {
		// A proxy can change the host that the origin is compared with.
		_ = protection.AddTrustedOrigin(public.Scheme + "://" + public.Host)
	}
	return protection.Check(r) == nil
}

func (p *Page) submit(w http.ResponseWriter, r *http.Request, open *link, data pageData) {
	p.submitting.Lock()
	defer p.submitting.Unlock()
	if p.find(open.code) != open { // the form was sent twice
		render(w, http.StatusNotFound, pageData{})
		return
	}

	// The write timeout of HTTP mode can be shorter than the test of the login.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(time.Minute))
	r.Body = http.MaxBytesReader(w, r.Body, maxFormSize)
	authorization, err := ReadForm(r)
	data.User, data.Method, data.Ticked = r.PostFormValue("username"), r.PostFormValue("method"), r.PostFormValue("remember") != ""
	if err != nil {
		data.Error = err.Error()
		render(w, http.StatusBadRequest, data)
		return
	}
	remember := data.Remember == RememberAlways || data.Remember == RememberAsk && data.Ticked
	note, err := p.Submit(authorization, remember)
	if err != nil {
		data.Error = err.Error()
		if open.failures++; open.failures >= maxFailures {
			data.Form = false
			data.Error += " This link does not work any more after so many failures. Use a new link to try again."
		}
		render(w, http.StatusUnprocessableEntity, data)
		if !data.Form {
			p.close(open)
		}
		return
	}
	render(w, http.StatusOK, pageData{OpenGrok: p.OpenGrok, Done: true, Note: note})
	// After the answer is sent, because the login command exits then.
	p.close(open)
}

// ReadForm returns the Authorization header for the fields of a login form.
func ReadForm(r *http.Request) (string, error) {
	if err := r.ParseForm(); err != nil {
		return "", errors.New("The form could not be read. Enter the login again.")
	}
	user, password := strings.TrimSpace(r.PostFormValue("username")), r.PostFormValue("password")
	token := strings.TrimSpace(r.PostFormValue("token"))
	switch r.PostFormValue("method") { // the fields of the other one are hidden
	case "token":
		user, password = "", ""
		if token == "" {
			return "", errors.New("Enter the token.")
		}
	case "password":
		token = ""
	}
	switch {
	case token != "" && (user != "" || password != ""):
		return "", errors.New("Enter either a user name and password or a token, not both.")
	case strings.ContainsFunc(token, func(c rune) bool { return c <= ' ' || c > '~' }):
		return "", errors.New("The token contains a space or a special character. Enter only the token, without the word Bearer.")
	case token != "":
		return "Bearer " + token, nil
	case user == "" || password == "":
		return "", errors.New("Enter both the user name and the password.")
	case strings.Contains(user, ":"):
		return "", errors.New("The user name must not contain a colon.")
	}
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password)), nil
}

func render(w http.ResponseWriter, status int, data pageData) {
	renderTemplate(w, status, "page.html", data)
}

func renderTemplate(w http.ResponseWriter, status int, name string, data any) {
	var page bytes.Buffer
	if err := pageTemplate.ExecuteTemplate(&page, name, data); err != nil {
		http.Error(w, "the page could not be shown", http.StatusInternalServerError)
		return
	}
	// A browser that stops reading must not hold up the next request.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Second))
	w.Header().Set("Content-Length", strconv.Itoa(page.Len()))
	w.WriteHeader(status)
	_, _ = w.Write(page.Bytes())
	_ = http.NewResponseController(w).Flush()
}
