// SPDX-License-Identifier: Apache-2.0

package login

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Good news goes away by itself, but a warning stays until the next page.
func TestListMessagesAndDetails(t *testing.T) {
	w := httptest.NewRecorder()
	RenderServers(w, http.StatusOK, ServersPage{View: "list", Notice: "work is saved.", Warnings: []string{"Log in again."},
		Servers: []ServerRow{{Name: "work", Login: "None", Insecure: true, Works: true, Projects: 14, Refused: "File lists"}}})
	for _, want := range []string{
		`<p class="toast" role="status">work is saved.</p>`, `<p class="warning" tabindex="-1" autofocus>Log in again.</p>`,
		`<dt>Certificate</dt><dd class="caution">Not checked</dd>`, "<dt>Projects</dt><dd>14</dd>", "<dd>File lists<small>OpenGrok does not allow this without a login.",
	} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("no %s in %s", want, w.Body)
		}
	}
}
