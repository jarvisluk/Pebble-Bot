package secretstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"strings"
	"time"
)

type ProviderMatch struct {
	Provider string `json:"provider"`
	ItemID   string `json:"itemId"`
	Title    string `json:"title"`
	Username string `json:"username,omitempty"`
	Vault    string `json:"vault,omitempty"`
}

type FieldMapping struct {
	Name   string
	Kind   string
	Secret bool
}

type opListItem struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Vault struct {
		Name string `json:"name"`
	} `json:"vault"`
	AdditionalInfo string `json:"additional_information"`
	URLs           []struct {
		Href string `json:"href"`
	} `json:"urls"`
}

type opFullItem struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Fields []struct {
		ID      string `json:"id"`
		Type    string `json:"type"`
		Purpose string `json:"purpose"`
		Label   string `json:"label"`
		Value   string `json:"value"`
		TOTP    string `json:"totp"`
	} `json:"fields"`
}

func ExtractHost(rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return ""
	}
	if !strings.Contains(rawURL, "://") {
		rawURL = "https://" + rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(u.Hostname()))
}

func hostsMatch(targetHost, candidateURL string) bool {
	if targetHost == "" {
		return false
	}
	candHost := ExtractHost(candidateURL)
	if candHost == "" {
		return false
	}
	if candHost == targetHost {
		return true
	}
	t := strings.TrimPrefix(targetHost, "www.")
	c := strings.TrimPrefix(candHost, "www.")
	if t == c {
		return true
	}
	return strings.HasSuffix(t, "."+c) || strings.HasSuffix(c, "."+t)
}

func FindOnePasswordMatches(ctx context.Context, rawURL string) []ProviderMatch {
	targetHost := ExtractHost(rawURL)
	if targetHost == "" {
		return nil
	}
	opBin, err := exec.LookPath("op")
	if err != nil {
		return nil
	}
	runCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, opBin, "item", "list", "--categories", "login", "--format", "json")
	out, err := cmd.Output()
	if err != nil || len(out) == 0 {
		return nil
	}
	return matchOPItemsJSON(out, targetHost)
}

func matchOPItemsJSON(raw []byte, targetHost string) []ProviderMatch {
	var items []opListItem
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil
	}
	matches := make([]ProviderMatch, 0, 4)
	for _, item := range items {
		matched := false
		for _, u := range item.URLs {
			if hostsMatch(targetHost, u.Href) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		matches = append(matches, ProviderMatch{
			Provider: "onepassword",
			ItemID:   strings.TrimSpace(item.ID),
			Title:    strings.TrimSpace(item.Title),
			Username: strings.TrimSpace(item.AdditionalInfo),
			Vault:    strings.TrimSpace(item.Vault.Name),
		})
		if len(matches) >= 5 {
			break
		}
	}
	return matches
}

func ReadOnePasswordItem(ctx context.Context, itemID string, fields []FieldMapping) (map[string]string, error) {
	itemID = strings.TrimSpace(itemID)
	if itemID == "" {
		return nil, errors.New("itemId is required")
	}
	opBin, err := exec.LookPath("op")
	if err != nil {
		return nil, errors.New("1Password CLI (op) is not installed")
	}
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, opBin, "item", "get", itemID, "--format", "json")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("1Password read failed: %w", err)
	}
	return extractOPFields(out, fields)
}

func extractOPFields(raw []byte, requested []FieldMapping) (map[string]string, error) {
	var item opFullItem
	if err := json.Unmarshal(raw, &item); err != nil {
		return nil, fmt.Errorf("parse 1Password item: %w", err)
	}
	var username, password, otp string
	byLabel := make(map[string]string, len(item.Fields))
	for _, f := range item.Fields {
		purpose := strings.ToUpper(strings.TrimSpace(f.Purpose))
		ftype := strings.ToUpper(strings.TrimSpace(f.Type))
		lbl := strings.ToLower(strings.TrimSpace(f.Label))
		if lbl != "" && f.Value != "" {
			byLabel[lbl] = f.Value
		}
		switch {
		case purpose == "USERNAME" && username == "":
			username = f.Value
		case purpose == "PASSWORD" && password == "":
			password = f.Value
		case (ftype == "OTP" || f.TOTP != "") && otp == "":
			if f.TOTP != "" {
				otp = f.TOTP
			} else {
				otp = f.Value
			}
		}
	}

	if len(requested) == 0 {
		if password == "" {
			return nil, errors.New("1Password item has no password field")
		}
		return map[string]string{"": password}, nil
	}

	out := make(map[string]string, len(requested))
	for _, req := range requested {
		kind := strings.ToLower(strings.TrimSpace(req.Kind))
		nameLower := strings.ToLower(strings.TrimSpace(req.Name))
		var val string
		switch {
		case kind == "username" || kind == "email" || (!req.Secret && (nameLower == "username" || nameLower == "email" || nameLower == "user" || nameLower == "account")):
			val = username
		case kind == "password" || (req.Secret && (nameLower == "password" || nameLower == "pass" || nameLower == "passwd")):
			val = password
		case kind == "otp" || nameLower == "otp" || nameLower == "code" || nameLower == "totp":
			val = otp
		default:
			if v, ok := byLabel[nameLower]; ok {
				val = v
			} else if req.Secret {
				val = password
			} else {
				val = username
			}
		}
		if strings.TrimSpace(val) == "" {
			return nil, fmt.Errorf("1Password item missing value for field %q", req.Name)
		}
		out[req.Name] = val
	}
	return out, nil
}
