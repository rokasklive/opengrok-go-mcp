// SPDX-License-Identifier: Apache-2.0

package login

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/zalando/go-keyring"
)

func TestMain(m *testing.M) {
	keyring.MockInit() // never the credential store of the computer
	os.Exit(m.Run())
}

func testPage(submit func(string, bool) (string, error)) *Page {
	return &Page{
		OpenGrok: "https://grok.example.com/source",
		Warnings: []string{"This login will be shared."},
		Remember: func() Remember { return RememberAsk },
		Submit:   submit,
	}
}

func open(t *testing.T, page *Page) (string, <-chan struct{}) {
	t.Helper()
	link, done, err := page.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		page.mu.Lock()
		current := page.link
		page.mu.Unlock()
		if current != nil {
			page.close(current)
		}
	})
	return link, done
}

func send(t *testing.T, method, link string, form url.Values, change func(*http.Request)) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, link, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if change != nil {
		change(req)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(body)
}

var jane = url.Values{"username": {"jane"}, "password": {" s3cret: "}}

func TestPageTakesOneLogin(t *testing.T) {
	var got []string
	page := testPage(func(header string, remember bool) (string, error) {
		got = append(got, header)
		if !remember {
			t.Error("remember = false, want the box to count")
		}
		return "a note", nil
	})
	link, done := open(t, page)
	if again, _ := open(t, page); again != link {
		t.Error("a second Open returned another link")
	}

	resp, body := send(t, http.MethodGet, link, nil, nil)
	for _, want := range []string{"https://grok.example.com/source", "This login will be shared.", `type="password"`, `name="remember"`} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	for name, want := range map[string]string{"Cache-Control": "no-store", "Referrer-Policy": "same-origin"} {
		if resp.Header.Get(name) != want {
			t.Errorf("%s = %q, want %q", name, resp.Header.Get(name), want)
		}
	}
	if policy := resp.Header.Get("Content-Security-Policy"); !strings.Contains(policy, "default-src 'none'") || !strings.Contains(policy, "frame-ancestors 'none'") {
		t.Errorf("Content-Security-Policy = %q", policy)
	}

	form := url.Values{"remember": {"yes"}}
	for name, value := range jane {
		form[name] = value
	}
	resp, body = send(t, http.MethodPost, link, form, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Logged in") || !strings.Contains(body, "a note") || strings.Contains(body, "s3cret") {
		t.Fatalf("status %d, body:\n%s", resp.StatusCode, body)
	}
	<-done
	// Spaces and colons belong to the password: jane: s3cret:
	if len(got) != 1 || got[0] != "Basic amFuZTogczNjcmV0OiA=" {
		t.Errorf("logins = %q", got)
	}
	if next, _ := open(t, page); next == link {
		t.Error("the used link was given out again")
	}
}

// A browser runs the script only if the policy has the hash of its exact text.
func TestPagePictureAndScript(t *testing.T) {
	page := testPage(nil)
	link, _ := open(t, page)
	resp, body := send(t, http.MethodGet, link, nil, nil)

	scripts := regexp.MustCompile(`(?s)<script>(.*?)</script>`).FindAllStringSubmatch(body, -1)
	if len(scripts) != 1 {
		t.Fatalf("the page has %d scripts, want 1", len(scripts))
	}
	sum := sha256.Sum256([]byte(scripts[0][1]))
	policy := resp.Header.Get("Content-Security-Policy")
	if want := "script-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "';"; !strings.Contains(policy, want) {
		t.Errorf("Content-Security-Policy = %q, want %q", policy, want)
	}

	pictures := regexp.MustCompile(`<img src="([^"]+)"`).FindAllStringSubmatch(body, -1)
	// One missing drawing stops the whole film, and an unused one is dead weight.
	if art, err := pageArt.ReadDir("art"); err != nil || len(pictures) != len(art) {
		t.Fatalf("the page has %d pictures and the program %d (%v)", len(pictures), len(art), err)
	}
	seen := map[string]bool{}
	for _, picture := range pictures {
		if seen[picture[1]] {
			t.Errorf("%s is on the page twice", picture[1])
		}
		seen[picture[1]] = true
		resp, _ := send(t, http.MethodGet, link[:strings.LastIndex(link, "/")+1]+picture[1], nil, nil)
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/webp" {
			t.Errorf("%s: status %d, headers %v", picture[1], resp.StatusCode, resp.Header)
		}
	}
}

// The server stops after the last page, so that page cannot load anything.
func TestLastPageHasItsPictures(t *testing.T) {
	for name, result := range map[string]error{"logged in": nil, "too many failures": errors.New("wrong")} {
		t.Run(name, func(t *testing.T) {
			link, done := open(t, testPage(func(string, bool) (string, error) { return "", result }))
			var body string
			for ended := false; !ended; {
				_, body = send(t, http.MethodPost, link, jane, nil)
				select {
				case <-done:
					ended = true
				default:
				}
			}
			if strings.Count(body, "<img ") == 0 || strings.Contains(body, ".webp") || strings.Count(body, `<img src="data:image/webp;base64,`) != strings.Count(body, "<img ") {
				t.Errorf("a picture is not in the last page:\n%.4000s", body)
			}
		})
	}
}

func TestPageRefusesOtherWebsites(t *testing.T) {
	page := testPage(func(string, bool) (string, error) {
		t.Error("a refused form was submitted")
		return "", nil
	})
	link, _ := open(t, page)
	tests := map[string]struct {
		link   string
		change func(*http.Request)
		want   int
	}{
		"other host name": {link, func(r *http.Request) { r.Host = "evil.example.com" }, http.StatusForbidden},
		"other website":   {link, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, http.StatusForbidden},
		"other origin":    {link, func(r *http.Request) { r.Header.Set("Origin", "https://evil.example.com") }, http.StatusForbidden},
		"hidden origin":   {link, func(r *http.Request) { r.Header.Set("Origin", "null") }, http.StatusForbidden},
		"wrong code":      {link[:len(link)-1], nil, http.StatusNotFound},
		"no code":         {link[:strings.LastIndex(link, "/")+1], nil, http.StatusNotFound},
		"form that is too big": {link, func(r *http.Request) {
			r.Body = io.NopCloser(strings.NewReader("password=" + strings.Repeat("x", maxFormSize)))
			r.ContentLength = -1
		}, http.StatusBadRequest},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			if resp, body := send(t, http.MethodPost, test.link, jane, test.change); resp.StatusCode != test.want || strings.Contains(body, "s3cret") {
				t.Errorf("status = %d, want %d; body:\n%s", resp.StatusCode, test.want, body)
			}
		})
	}
}

func TestPageBehindAnotherServer(t *testing.T) {
	page := testPage(func(string, bool) (string, error) { return "", nil })
	page.PublicURL = "https://mcp.example.com/grok/"
	link, done := open(t, page)
	if !strings.HasPrefix(link, "https://mcp.example.com/grok/login/") {
		t.Fatalf("link = %q", link)
	}
	req := httptest.NewRequest(http.MethodPost, "http://10.0.0.1:8765"+strings.TrimPrefix(link, "https://mcp.example.com/grok"), strings.NewReader(jane.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://mcp.example.com")
	recorder := httptest.NewRecorder()
	page.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body:\n%s", recorder.Code, recorder.Body)
	}
	<-done
}

func TestPageEndsAfterRepeatedFailures(t *testing.T) {
	page := testPage(func(string, bool) (string, error) { return "", errors.New("Not <accepted>.") })
	link, done := open(t, page)
	form := url.Values{"username": {`j"ane`}, "password": {"s3cret"}, "remember": {"yes"}}
	for i := range maxFailures {
		resp, body := send(t, http.MethodPost, link, form, nil)
		if i == 0 && (!strings.Contains(body, `value="j&#34;ane"`) || !strings.Contains(body, " checked>") || strings.Contains(body, "s3cret")) {
			t.Errorf("want the user name and the box kept, but not the password:\n%s", body)
		}
		if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, "Not &lt;accepted&gt;.") {
			t.Fatalf("status = %d, body:\n%s", resp.StatusCode, body)
		}
		if last := i == maxFailures-1; strings.Contains(body, "<form") == last {
			t.Errorf("attempt %d: form shown = %t", i+1, !last)
		}
	}
	<-done
}

func TestFormSentTwiceSubmitsOnce(t *testing.T) {
	var submitted int
	page := testPage(func(string, bool) (string, error) { submitted++; return "", nil })
	page.PublicURL = "https://mcp.example.com"
	link, _ := open(t, page)
	var group sync.WaitGroup
	for range 5 {
		group.Go(func() {
			req := httptest.NewRequest(http.MethodPost, link, strings.NewReader(jane.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			page.ServeHTTP(httptest.NewRecorder(), req)
		})
	}
	group.Wait()
	if submitted != 1 {
		t.Errorf("submitted %d times, want 1", submitted)
	}
}

func TestReadForm(t *testing.T) {
	tests := map[string]struct {
		form       url.Values
		want, fail string
	}{
		"token":            {url.Values{"token": {" abc.def \n"}}, "Bearer abc.def", ""},
		"token and login":  {url.Values{"token": {"abc"}, "username": {"jane"}}, "", "not both"},
		"token with word":  {url.Values{"token": {"Bearer abc"}}, "", "without the word Bearer"},
		"token with break": {url.Values{"token": {"abc\r\nX-Other: 1"}}, "", "special character"},
		"nothing":          {url.Values{}, "", "both the user name and the password"},
		"no password":      {url.Values{"username": {"jane"}}, "", "both the user name and the password"},
		"colon in name":    {url.Values{"username": {"a:b"}, "password": {"c"}}, "", "colon"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := ReadForm(&http.Request{Method: http.MethodPost, PostForm: test.form, Form: test.form})
			if got != test.want || (err == nil) != (test.fail == "") || err != nil && !strings.Contains(err.Error(), test.fail) {
				t.Errorf("ReadForm() = %q, %v; want %q, %q", got, err, test.want, test.fail)
			}
		})
	}
}

func TestSavedLoginBelongsToOneAddress(t *testing.T) {
	keyring.MockInit()
	const web = "https://grok.example.com/source"
	if err := NewStore(web+"/api/v1", web, false).Save("Basic abc"); err != nil {
		t.Fatal(err)
	}
	tests := map[string]struct {
		api, web string
		shared   bool
		want     string
	}{
		"same address":      {web + "/api/v1", web, false, "Basic abc"},
		"written otherwise": {"HTTPS://Grok.Example.com:443/source/api/v1/", "https://GROK.example.com/source/", false, "Basic abc"},
		"HTTP mode":         {web + "/api/v1", web, true, ""},
		"other host":        {"https://other.example.com/source/api/v1", "https://other.example.com/source", false, ""},
		"other path":        {"https://grok.example.com/Source/api/v1", "https://grok.example.com/Source", false, ""},
		"other scheme":      {"http://grok.example.com/source/api/v1", "http://grok.example.com/source", false, ""},
		"other web address": {web + "/api/v1", "https://other.example.com/source", false, ""},
		"other API address": {"https://other.example.com/api/v1", web, false, ""},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			if got, err := NewStore(test.api, test.web, test.shared).Load(); got != test.want || err != nil {
				t.Errorf("Load() = %q, %v; want %q", got, err, test.want)
			}
		})
	}
}

func TestUnusableStoreIsAskedOnce(t *testing.T) {
	keyring.MockInitWithError(errors.New("dismissed"))
	defer keyring.MockInit()
	store := NewStore("https://a/api/v1", "https://a", false)
	if _, err := store.Load(); err == nil {
		t.Fatal("Load() error = nil")
	}
	keyring.MockInit() // another attempt would succeed now
	if _, err := store.Load(); err == nil {
		t.Error("the store was asked again")
	}
}

// Only the fields that the user sees count.
func TestReadFormUsesTheChosenKind(t *testing.T) {
	for method, want := range map[string]string{"password": "Basic amFuZTpwYXNz", "token": "Bearer abc"} {
		r := httptest.NewRequest("POST", "/", strings.NewReader("username=jane&password=pass&token=abc&method="+method))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if got, err := ReadForm(r); err != nil || got != want {
			t.Errorf("%s: %q, %v", method, got, err)
		}
	}
}

// The cursor starts in one place, and never past a warning.
func TestServersPageFocus(t *testing.T) {
	for name, test := range map[string]struct {
		page ServersPage
		want string
	}{
		"login step":          {ServersPage{View: "form", AskLogin: true, LoginStep: true}, `name="username"`},
		"step with a problem": {ServersPage{View: "form", AskLogin: true, LoginStep: true, Error: "Wrong."}, `name="username"`},
		"step with a warning": {ServersPage{View: "form", AskLogin: true, LoginStep: true, Warnings: []string{"One.", "Two."}}, "One."},
		"step with both":      {ServersPage{View: "form", AskLogin: true, LoginStep: true, Error: "Wrong.", Warnings: []string{"One."}}, "Wrong."},
		"login":               {ServersPage{View: "login", Method: "token"}, `name="token"`},
		"login with warning":  {ServersPage{View: "login", Warnings: []string{"One."}}, "One."},
		"new server":          {ServersPage{View: "form"}, `name="name"`},
		"form with a problem": {ServersPage{View: "form", Error: "Wrong."}, "Wrong."},
	} {
		answer := httptest.NewRecorder()
		RenderServers(answer, 200, test.page)
		var focused []string
		for line := range strings.SplitSeq(answer.Body.String(), "<") {
			if strings.Contains(line, " autofocus") {
				focused = append(focused, line)
			}
		}
		if len(focused) != 1 || !strings.Contains(focused[0], test.want) {
			t.Errorf("%s: focus on %q, want %s", name, focused, test.want)
		}
	}
}
