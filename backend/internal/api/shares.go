package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"recording-manager/internal/audio"
	"recording-manager/internal/models"
	"recording-manager/internal/store"
)

// ---- Staff: share links -------------------------------------------------------------

func (a *API) listShares(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	out, err := a.store.ListShares(r.Context(), store.ShareFilter{
		CustomerID: q.Get("customer_id"), ProjectID: q.Get("project_id"), GreetingID: q.Get("greeting_id")})
	if err != nil {
		return err
	}
	return writeJSON(w, out)
}

func (a *API) createShare(w http.ResponseWriter, r *http.Request) error {
	var in store.ShareInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	l, err := a.store.CreateShare(r.Context(), in, uid(r))
	if err != nil {
		return err
	}
	return writeJSON(w, l)
}

func (a *API) updateShare(w http.ResponseWriter, r *http.Request) error {
	var in store.ShareInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	l, err := a.store.UpdateShare(r.Context(), r.PathValue("id"), in)
	if err != nil {
		return err
	}
	return writeJSON(w, l)
}

func (a *API) deleteShare(w http.ResponseWriter, r *http.Request) error {
	if err := a.store.DeleteShare(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// ---- Staff: change requests ---------------------------------------------------------

func (a *API) listRequests(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	out, err := a.store.ListRequests(r.Context(), store.RequestFilter{Status: q.Get("status"), CustomerID: q.Get("customer_id"),
		GreetingID: q.Get("greeting_id"), ProjectID: q.Get("project_id"), ShareLinkID: q.Get("share_link_id")})
	if err != nil {
		return err
	}
	return writeJSON(w, out)
}

func (a *API) requestCounts(w http.ResponseWriter, r *http.Request) error {
	c, err := a.store.CountRequests(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, c)
}

func (a *API) getRequest(w http.ResponseWriter, r *http.Request) error {
	v, err := a.store.GetRequest(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	return writeJSON(w, v)
}

func (a *API) createRequest(w http.ResponseWriter, r *http.Request) error {
	var in store.RequestInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	req, err := a.store.CreateRequest(r.Context(), in, uid(r))
	if err != nil {
		return err
	}
	v, err := a.store.GetRequest(r.Context(), req.ID)
	if err != nil {
		return err
	}
	return writeJSON(w, v)
}

func (a *API) updateRequest(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Status string `json:"status"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	v, err := a.store.SetRequestStatus(r.Context(), r.PathValue("id"), in.Status, uid(r))
	if err != nil {
		return err
	}
	return writeJSON(w, v)
}

func (a *API) deleteRequest(w http.ResponseWriter, r *http.Request) error {
	if err := a.store.DeleteRequest(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) commentRequest(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Body string `json:"body"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	u := currentUser(r)
	if _, err := a.store.AddComment(r.Context(), r.PathValue("id"), "staff", u.Name, &u.ID, in.Body); err != nil {
		return err
	}
	v, err := a.store.GetRequest(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	return writeJSON(w, v)
}

// applyRequestVariables copies the values a customer suggested to where the
// change is being made. The blocks that use them become out of date.
func (a *API) applyRequestVariables(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if err := a.store.ApplyRequestVariables(r.Context(), id, uid(r)); err != nil {
		return err
	}
	v, err := a.store.GetRequest(r.Context(), id)
	if err != nil {
		return err
	}
	if v.Status == models.RequestOpen {
		if v, err = a.store.SetRequestStatus(r.Context(), id, models.RequestInProgress, uid(r)); err != nil {
			return err
		}
	}
	return writeJSON(w, v)
}

// ---- Public: what a share link opens --------------------------------------------------

const shareEmailCookie = "recmgr_share_email"

var errEmailRequired = errors.New("enter your email to open this link")

// openShare resolves the link and, when it has an email allowlist, the
// visitor's address from the cookie set by shareAccess.
func (a *API) openShare(r *http.Request) (*models.ShareLink, string, error) {
	l, err := a.store.ShareByToken(r.Context(), r.PathValue("token"))
	if err != nil {
		return nil, "", err
	}
	email := ""
	if c, err := r.Cookie(shareEmailCookie); err == nil {
		email = c.Value
	}
	if len(l.AllowedEmails.V) > 0 && !store.EmailAllowed(l.AllowedEmails.V, email) {
		return nil, "", errEmailRequired
	}
	return l, email, nil
}

func (a *API) shareView(w http.ResponseWriter, r *http.Request) error {
	l, email, err := a.openShare(r)
	if err != nil {
		return err
	}
	if r.URL.Query().Get("refresh") == "" {
		a.store.TouchShare(r.Context(), l.ID)
	}
	out, err := a.store.PublicShare(r.Context(), l, email)
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex")
	return writeJSON(w, out)
}

// shareAccess checks an email against the link's allowlist and remembers it.
func (a *API) shareAccess(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Email string `json:"email"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	token := r.PathValue("token")
	key := "share|" + clientIP(r) + "|" + token
	if !a.shares.allow(key) {
		return fmt.Errorf("%w: too many attempts; try again in a few minutes", errTooMany)
	}
	l, err := a.store.ShareByToken(r.Context(), token)
	if err != nil {
		return err
	}
	if !store.EmailAllowed(l.AllowedEmails.V, in.Email) {
		a.shares.fail(key)
		return fmt.Errorf("%w: that email doesn't have access to this link; check with your contact", errForbidden)
	}
	exp := time.Now().Add(90 * 24 * time.Hour)
	if l.ExpiresAt != nil && l.ExpiresAt.Before(exp) {
		exp = *l.ExpiresAt
	}
	http.SetCookie(w, &http.Cookie{Name: shareEmailCookie, Value: strings.ToLower(strings.TrimSpace(in.Email)), Path: "/api/share/" + token, Expires: exp,
		HttpOnly: true, Secure: secure(r), SameSite: http.SameSiteLaxMode})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) shareAudio(w http.ResponseWriter, r *http.Request) error {
	l, _, err := a.openShare(r)
	if err != nil {
		return err
	}
	id := r.PathValue("greeting")
	if err := a.store.SharedGreeting(r.Context(), l, id); err != nil {
		return err
	}
	section := -1
	if s := r.URL.Query().Get("section"); s != "" {
		if section, err = strconv.Atoi(s); err != nil {
			return fmt.Errorf("%w: bad section", store.ErrInvalid)
		}
	}
	pcm, _, err := a.store.Assemble(r.Context(), id, section)
	if err != nil {
		var missing *store.MissingError
		if errors.As(err, &missing) {
			return fmt.Errorf("%w: this greeting isn't fully recorded yet", store.ErrInvalid)
		}
		return err
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Cache-Control", "private, no-store")
	serveBytes(w, r, audio.WAV(pcm))
	return nil
}

// countPost limits how many requests and replies one visitor can send.
func (a *API) countPost(r *http.Request) error {
	key := "post|" + clientIP(r) + "|" + r.PathValue("token")
	if !a.shares.allow(key) {
		return fmt.Errorf("%w: you've sent a lot of messages; try again in a few minutes", errTooMany)
	}
	a.shares.fail(key)
	return nil
}

func (a *API) shareRequest(w http.ResponseWriter, r *http.Request) error {
	l, email, err := a.openShare(r)
	if err != nil {
		return err
	}
	var in store.RequestInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if err := a.countPost(r); err != nil {
		return err
	}
	if email != "" {
		in.Email = email // the address they opened the link with
	}
	in.CustomerID = nil
	if _, err := a.store.CreatePublicRequest(r.Context(), l, in); err != nil {
		return err
	}
	return a.writePublicShare(w, r, l, email)
}

func (a *API) shareComment(w http.ResponseWriter, r *http.Request) error {
	l, email, err := a.openShare(r)
	if err != nil {
		return err
	}
	if !l.AllowRequests {
		return fmt.Errorf("%w: replies are turned off for this link", store.ErrInvalid)
	}
	var in struct {
		Name string `json:"name"`
		Body string `json:"body"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if err := a.countPost(r); err != nil {
		return err
	}
	rid := r.PathValue("request")
	if err := a.store.PublicRequestOnLink(r.Context(), l.ID, rid); err != nil {
		return err
	}
	name := in.Name
	if name == "" {
		name = email
	}
	if _, err := a.store.AddComment(r.Context(), rid, "customer", name, nil, in.Body); err != nil {
		return err
	}
	return a.writePublicShare(w, r, l, email)
}

func (a *API) writePublicShare(w http.ResponseWriter, r *http.Request, l *models.ShareLink, email string) error {
	out, err := a.store.PublicShare(r.Context(), l, email)
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "no-store")
	return writeJSON(w, out)
}

// ---- Staff: making the change and sending it for review ---------------------------

func (a *API) startWork(w http.ResponseWriter, r *http.Request) error {
	var in store.StartInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	v, err := a.store.StartWork(r.Context(), r.PathValue("id"), in, uid(r))
	if err != nil {
		return err
	}
	return writeJSON(w, v)
}

func (a *API) sendReview(w http.ResponseWriter, r *http.Request) error {
	var in store.ReviewInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	rv, err := a.store.SendReview(r.Context(), r.PathValue("id"), in, uid(r))
	if err != nil {
		return err
	}
	return writeJSON(w, rv)
}

func (a *API) withdrawReview(w http.ResponseWriter, r *http.Request) error {
	if err := a.store.WithdrawReview(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// ---- Public: a review link ---------------------------------------------------------

func (a *API) reviewView(w http.ResponseWriter, r *http.Request) error {
	rv, err := a.store.ReviewByToken(r.Context(), r.PathValue("token"))
	if err != nil {
		return err
	}
	if r.URL.Query().Get("refresh") == "" {
		a.store.TouchReview(r.Context(), rv.ID)
	}
	out, err := a.store.PublicReview(r.Context(), rv)
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex")
	return writeJSON(w, out)
}

func (a *API) reviewAudio(w http.ResponseWriter, r *http.Request) error {
	rv, err := a.store.ReviewByToken(r.Context(), r.PathValue("token"))
	if err != nil {
		return err
	}
	pcm, err := a.store.ReviewSnapshotAudio(r.Context(), rv, r.PathValue("snapshot"))
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	serveBytes(w, r, audio.WAV(pcm))
	return nil
}

func (a *API) reviewDecision(w http.ResponseWriter, r *http.Request) error {
	rv, err := a.store.ReviewByToken(r.Context(), r.PathValue("token"))
	if err != nil {
		return err
	}
	var in store.DecisionInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if err := a.countPost(r); err != nil {
		return err
	}
	if err := a.store.DecideReview(r.Context(), rv, in); err != nil {
		return err
	}
	if rv, err = a.store.ReviewByToken(r.Context(), r.PathValue("token")); err != nil {
		return err
	}
	out, err := a.store.PublicReview(r.Context(), rv)
	if err != nil {
		return err
	}
	return writeJSON(w, out)
}
