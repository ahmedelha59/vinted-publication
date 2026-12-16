package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"text/template"
	"time"
)

type Publisher struct {
	cfg    TargetConfig
	client *http.Client
	body   *template.Template
	url    *template.Template
}

var funcs = template.FuncMap{
	// {{json .title}} -> chaîne JSON correctement échappée
	"json": func(v any) (string, error) {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false) // garder <p> lisible au lieu de \u003cp\u003e
		if err := enc.Encode(v); err != nil {
			return "", err
		}
		return strings.TrimSuffix(buf.String(), "\n"), nil
	},
	// {{split .tags ","}} -> []string nettoyé
	"split": func(s, sep string) []string {
		var out []string
		for _, p := range strings.Split(s, sep) {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		if out == nil {
			out = []string{}
		}
		return out
	},
	"trim": strings.TrimSpace,
	"default": func(def, v string) string {
		if v == "" {
			return def
		}
		return v
	},
}

func NewPublisher(c TargetConfig) (*Publisher, error) {
	body, err := template.New("body").Funcs(funcs).Option("missingkey=zero").Parse(c.Body)
	if err != nil {
		return nil, fmt.Errorf("template body: %w", err)
	}
	u, err := template.New("url").Funcs(funcs).Parse(c.URL)
	if err != nil {
		return nil, fmt.Errorf("template url: %w", err)
	}
	return &Publisher{cfg: c, client: &http.Client{Timeout: c.Timeout}, body: body, url: u}, nil
}

func (p *Publisher) Render(a Article) (url string, body []byte, err error) {
	var ub, bb bytes.Buffer
	if err = p.url.Execute(&ub, a); err != nil {
		return
	}
	if err = p.body.Execute(&bb, a); err != nil {
		return
	}
	return ub.String(), bb.Bytes(), nil
}

// Publish envoie l'article et retourne l'id distant (si id_field configuré).
func (p *Publisher) Publish(ctx context.Context, a Article) (string, error) {
	url, body, err := p.Render(a)
	if err != nil {
		return "", err
	}
	var lastErr error
	for attempt := 0; attempt <= p.cfg.MaxRetries; attempt++ {
		if attempt > 0 {
			wait := time.Duration(1<<(attempt-1)) * time.Second // 1s, 2s, 4s...
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(wait):
			}
		}
		remoteID, retry, err := p.do(ctx, url, body)
		if err == nil {
			return remoteID, nil
		}
		lastErr = err
		if !retry {
			break
		}
	}
	return "", lastErr
}

func (p *Publisher) do(ctx context.Context, url string, body []byte) (string, bool, error) {
	req, err := http.NewRequestWithContext(ctx, p.cfg.Method, url, bytes.NewReader(body))
	if err != nil {
		return "", false, err
	}
	for k, v := range p.cfg.Headers {
		req.Header.Set(k, v)
	}
	if req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("User-Agent", "article-bot/1.0")

	resp, err := p.client.Do(req)
	if err != nil {
		return "", true, err // erreur réseau : on retente
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	if !slices.Contains(p.cfg.SuccessCodes, resp.StatusCode) {
		retry := resp.StatusCode == 429 || resp.StatusCode >= 500
		return "", retry, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(respBody), 300))
	}
	if p.cfg.IDField == "" {
		return "", false, nil
	}
	return extractField(respBody, p.cfg.IDField), false, nil
}

// extractField lit un champ JSON, chemin pointé possible : "data.id"
func extractField(raw []byte, path string) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return ""
	}
	for _, k := range strings.Split(path, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			return ""
		}
		v = m[k]
	}
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case float64:
		return fmt.Sprintf("%.0f", t)
	default:
		return fmt.Sprint(t)
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
