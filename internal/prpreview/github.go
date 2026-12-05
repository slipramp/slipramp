package prpreview

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	AppID             int64  `json:"appId"`
	PrivateKeyFile    string `json:"privateKeyFile"`
	WebhookSecretFile string `json:"webhookSecretFile"`
	PublicURL         string `json:"publicUrl"`
}

type installationToken struct {
	BotLogin string    `json:"-"`
	Token    string    `json:"token"`
	Expires  time.Time `json:"expires_at"`
}

type client struct {
	appID    int64
	key      *rsa.PrivateKey
	http     *http.Client
	endpoint string
	tokens   map[string]installationToken
}

func newClient(cfg Config) (*client, []byte, error) {
	u, err := url.Parse(cfg.PublicURL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(cfg.PublicURL) > 2048 ||
		strings.ContainsAny(cfg.PublicURL, "() <>\r\n") {
		return nil, nil, errors.New("GitHub previews require an absolute public Slipramp web URL")
	}
	if cfg.AppID <= 0 {
		return nil, nil, errors.New("GitHub App ID must be positive")
	}
	data, err := os.ReadFile(cfg.PrivateKeyFile)
	if err != nil {
		return nil, nil, fmt.Errorf("read GitHub App key: %w", err)
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, nil, errors.New("expected PEM GitHub App private key")
	}
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		parsed, e := x509.ParsePKCS8PrivateKey(block.Bytes)
		var ok bool
		key, ok = parsed.(*rsa.PrivateKey)
		if e != nil || !ok {
			return nil, nil, errors.New("expected RSA GitHub App private key")
		}
	}
	secret, err := os.ReadFile(cfg.WebhookSecretFile)
	if err != nil {
		return nil, nil, fmt.Errorf("read GitHub webhook secret: %w", err)
	}
	secret = bytes.TrimRight(secret, "\r\n")
	if len(secret) == 0 {
		return nil, nil, errors.New("GitHub webhook secret is empty")
	}
	return &client{
		appID:    cfg.AppID,
		key:      key,
		endpoint: "https://api.github.com",
		tokens:   map[string]installationToken{},
		http:     &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}, secret, nil
}

type apiError int

func (e apiError) Error() string { return fmt.Sprintf("GitHub returned HTTP %d", int(e)) }

func (c *client) call(ctx context.Context, token, method, path string, body, response any) error {
	var payload io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint+path, payload)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode == http.StatusUnauthorized {
		for key, t := range c.tokens {
			if t.Token == token {
				delete(c.tokens, key)
			}
		}
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return apiError(res.StatusCode)
	}
	if response == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(response)
}

func (c *client) token(ctx context.Context, repo string, repoID int64) (string, error) {
	cacheKey := fmt.Sprintf("%s:%d", repo, repoID)
	if t := c.tokens[cacheKey]; t.Expires.After(time.Now().Add(time.Minute)) {
		return t.Token, nil
	}
	now := time.Now()
	encode := base64.RawURLEncoding.EncodeToString
	claims := fmt.Sprintf(
		`{"iat":%d,"exp":%d,"iss":"%d"}`, now.Add(-time.Minute).Unix(), now.Add(8*time.Minute).Unix(), c.appID,
	)
	message := encode([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + encode([]byte(claims))
	hash := sha256.Sum256([]byte(message))
	sig, err := rsa.SignPKCS1v15(rand.Reader, c.key, crypto.SHA256, hash[:])
	if err != nil {
		return "", err
	}
	jwt := message + "." + encode(sig)
	var installation struct {
		ID   int64
		Slug string `json:"app_slug"`
	}
	if err := c.call(ctx, jwt, "GET", "/repos/"+repo+"/installation", nil, &installation); err != nil {
		return "", err
	}
	var t installationToken
	name := strings.Split(repo, "/")[1]
	scope := map[string]any{"repositories": []string{name}}
	if repoID != 0 {
		scope = map[string]any{"repository_ids": []int64{repoID}}
	}
	if err := c.call(ctx, jwt, "POST", fmt.Sprintf("/app/installations/%d/access_tokens", installation.ID),
		scope, &t); err != nil {
		return "", err
	}
	if t.Token == "" {
		return "", errors.New("missing GitHub installation token")
	}
	if installation.Slug != "" {
		t.BotLogin = installation.Slug + "[bot]"
	}
	c.tokens[cacheKey] = t
	return t.Token, nil
}

var repoName = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9_.-]+$`)

func githubName(cloneURL string) string {
	name, ok := strings.CutPrefix(cloneURL, "git@github.com:")
	if !ok {
		u, err := url.Parse(cloneURL)
		if err != nil || !strings.EqualFold(u.Host, "github.com") || (u.Scheme != "https" && u.Scheme != "ssh") {
			return ""
		}
		name = strings.TrimPrefix(u.Path, "/")
	}
	name = strings.TrimSuffix(strings.TrimSuffix(name, "/"), ".git")
	if !repoName.MatchString(name) || strings.HasSuffix(name, "/.") || strings.HasSuffix(name, "/..") {
		return ""
	}
	return strings.ToLower(name)
}

func PullRequestURL(cloneURL string, number int) *string {
	name := githubName(cloneURL)
	if name == "" || number < 1 {
		return nil
	}
	link := fmt.Sprintf("https://github.com/%s/pull/%d", name, number)
	return &link
}

type pullRef struct {
	SHA, Ref string
	Repo     struct {
		ID       int64
		FullName string `json:"full_name"`
	}
}
type pull struct {
	Number      int
	State       string
	Base, Head  pullRef
	Association string `json:"author_association"`
}

func pages[T any](ctx context.Context, c *client, token, path string, visit func(T)) error {
	for page := 1; ; page++ {
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		var items []T
		if err := c.call(ctx, token, "GET", path+sep+"per_page=100&page="+strconv.Itoa(page), nil, &items); err != nil {
			return err
		}
		for _, item := range items {
			visit(item)
		}
		if len(items) < 100 {
			return nil
		}
	}
}

func (c *client) publish(ctx context.Context, p Preview, body string) (int64, error) {
	token, err := c.token(ctx, p.FullName, p.GitHubID)
	if err != nil {
		return 0, err
	}
	repo := "/repos/" + p.FullName
	comments := fmt.Sprintf("%s/issues/%d/comments", repo, p.Number)
	id := p.CommentID
	update := func() error {
		return c.call(ctx, token, "PATCH", fmt.Sprintf("%s/issues/comments/%d", repo, id), map[string]string{"body": body}, nil)
	}
	if id != 0 {
		err := update()
		if !errors.Is(err, apiError(http.StatusNotFound)) {
			return id, err
		}
		id = 0
	}
	// Recover a successful create whose response or database acknowledgement was lost.
	type issueComment struct {
		ID   int64
		Body string
		App  struct{ ID int64 } `json:"performed_via_github_app"`
		User struct{ Login, Type string }
	}
	err = pages(ctx, c, token, comments, func(entry issueComment) {
		bot := c.tokens[fmt.Sprintf("%s:%d", p.FullName, p.GitHubID)].BotLogin
		owned := entry.App.ID == c.appID || (bot != "" && entry.User.Type == "Bot" && strings.EqualFold(entry.User.Login, bot))
		if id == 0 && owned && strings.HasPrefix(entry.Body, marker(p)+"\n") {
			id = entry.ID
		}
	})
	if err != nil {
		return 0, err
	}
	if id != 0 {
		return id, update()
	}
	var created issueComment
	if err := c.call(ctx, token, "POST", comments, map[string]string{"body": body}, &created); err != nil {
		return 0, err
	}
	if created.ID <= 0 {
		return 0, errors.New("missing created GitHub comment identity")
	}
	return created.ID, nil
}
