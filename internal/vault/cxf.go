package vault

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

type cxfVersion struct {
	Major int `json:"major"`
	Minor int `json:"minor"`
}

type cxfEditableField struct {
	ID        string `json:"id,omitempty"`
	FieldType string `json:"fieldType,omitempty"`
	Value     string `json:"value"`
}

// flexString unmarshals either a plain JSON string or a CXF EditableField object {"value": "..."}.
type flexString string

func (f *flexString) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*f = ""
		return nil
	}
	if strings.HasPrefix(trimmed, "\"") {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		*f = flexString(s)
		return nil
	}
	var ef cxfEditableField
	if err := json.Unmarshal(data, &ef); err != nil {
		return err
	}
	*f = flexString(ef.Value)
	return nil
}

type cxfScope struct {
	URLs []string `json:"urls,omitempty"`
}

type cxfCredential struct {
	Type            string     `json:"type"`
	UserName        flexString `json:"userName,omitempty"`
	Username        flexString `json:"username,omitempty"`
	Password        flexString `json:"password,omitempty"`
	Secret          string     `json:"secret,omitempty"`
	Period          int        `json:"period,omitempty"`
	Digits          int        `json:"digits,omitempty"`
	Algorithm       string     `json:"algorithm,omitempty"`
	Counter         uint64     `json:"counter,omitempty"`
	Issuer          string     `json:"issuer,omitempty"`
	Content         flexString `json:"content,omitempty"`
	CredentialID    string     `json:"credentialId,omitempty"`
	RPID            string     `json:"rpId,omitempty"`
	RPName          string     `json:"rpName,omitempty"`
	UserDisplayName string     `json:"userDisplayName,omitempty"`
	UserHandle      string     `json:"userHandle,omitempty"`
	Key             string     `json:"key,omitempty"`
	PrivateKey      string     `json:"privateKey,omitempty"`
	SignCount       uint32     `json:"signCount,omitempty"`
	Transports      []string   `json:"transports,omitempty"`
	BackupEligible  *bool      `json:"backupEligible,omitempty"`
	BackupState     *bool      `json:"backupState,omitempty"`
	Codes           []string   `json:"codes,omitempty"`
}

type cxfItem struct {
	ID          string          `json:"id,omitempty"`
	Title       string          `json:"title,omitempty"`
	CreationAt  int64           `json:"creationAt,omitempty"`
	ModifiedAt  int64           `json:"modifiedAt,omitempty"`
	Scope       *cxfScope       `json:"scope,omitempty"`
	Tags        []string        `json:"tags,omitempty"`
	Credentials []cxfCredential `json:"credentials,omitempty"`
}

type cxfAccount struct {
	ID       string    `json:"id,omitempty"`
	UserName string    `json:"userName,omitempty"`
	Items    []cxfItem `json:"items,omitempty"`
}

type cxfHeader struct {
	Version             *cxfVersion  `json:"version,omitempty"`
	ExporterName        string       `json:"exporterName,omitempty"`
	ExporterDisplayName string       `json:"exporterDisplayName,omitempty"`
	Timestamp           int64        `json:"timestamp,omitempty"`
	Accounts            []cxfAccount `json:"accounts,omitempty"`
	Items               []cxfItem    `json:"items,omitempty"`
}

func isCXFJSON(trimmed string) bool {
	if !strings.HasPrefix(trimmed, "{") {
		return false
	}
	if strings.Contains(trimmed, ArchiveMagicV1) {
		return false
	}
	var hdr cxfHeader
	if err := json.Unmarshal([]byte(trimmed), &hdr); err != nil {
		return false
	}
	return len(hdr.Accounts) > 0 || (hdr.Version != nil && len(hdr.Items) > 0)
}

func ParseCXF(raw string) ([]ArchiveEntry, error) {
	var hdr cxfHeader
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &hdr); err != nil {
		return nil, fmt.Errorf("parse CXF JSON: %w", err)
	}
	var allItems []cxfItem
	for _, acc := range hdr.Accounts {
		allItems = append(allItems, acc.Items...)
	}
	allItems = append(allItems, hdr.Items...)
	if len(allItems) == 0 {
		return nil, errors.New("no items found in CXF payload")
	}

	source := strings.ToLower(strings.TrimSpace(hdr.ExporterName))
	if source == "" {
		source = "cxf"
	}

	var out []ArchiveEntry
	for _, item := range allItems {
		var urls []string
		if item.Scope != nil {
			urls = item.Scope.URLs
		}
		primaryURL := ""
		if len(urls) > 0 {
			primaryURL = strings.TrimSpace(urls[0])
		}
		hosts := NormalizeHosts(primaryURL, urls)

		var (
			hasBasicAuth  bool
			username      string
			password      string
			totpSecret    string
			otpType       string
			otpCounter    uint64
			otpAlg        string
			otpDigits     int
			otpPeriod     int
			note          string
			recoveryCodes []string
			passkeys      []cxfCredential
		)

		for _, cred := range item.Credentials {
			switch strings.ToLower(strings.TrimSpace(cred.Type)) {
			case "basic-auth":
				hasBasicAuth = true
				u := strings.TrimSpace(string(cred.UserName))
				if u == "" {
					u = strings.TrimSpace(string(cred.Username))
				}
				if u != "" {
					username = u
				}
				if p := string(cred.Password); p != "" {
					password = p
				}
			case "totp", "hotp", "steam":
				if sec := strings.TrimSpace(cred.Secret); sec != "" {
					totpSecret = sec
					otpType = NormalizeOTPType(cred.Type)
					otpCounter = cred.Counter
					otpAlg = strings.ToUpper(strings.TrimSpace(cred.Algorithm))
					otpDigits = cred.Digits
					otpPeriod = cred.Period
				}
			case "note":
				if n := strings.TrimSpace(string(cred.Content)); n != "" {
					if note == "" {
						note = n
					} else {
						note += "\n" + n
					}
				}
			case "recovery-codes", "backup-codes":
				recoveryCodes = append(recoveryCodes, cred.Codes...)
			case "passkey":
				passkeys = append(passkeys, cred)
			}
		}

		if hasBasicAuth || totpSecret != "" {
			title := strings.TrimSpace(item.Title)
			if title == "" {
				if len(hosts) > 0 {
					title = hosts[0]
				} else if username != "" {
					title = username
				} else {
					title = "Imported CXF Login"
				}
			}
			rc := NormalizeRecoveryCodes(recoveryCodes)
			out = append(out, ArchiveEntry{
				Kind:             KindWebsiteLogin,
				Title:            title,
				URL:              primaryURL,
				Hosts:            hosts,
				Username:         username,
				Tags:             normalizeStringList(item.Tags),
				AutoApprove:      true,
				OTPType:          otpType,
				OTPCounter:       otpCounter,
				HasRecoveryCodes: len(rc) > 0,
				ExternalSource:   source,
				Secret: SecretPayload{
					Password:      password,
					TOTPSecret:    totpSecret,
					OTPType:       otpType,
					OTPCounter:    otpCounter,
					OTPAlgorithm:  otpAlg,
					OTPDigits:     otpDigits,
					OTPPeriod:     otpPeriod,
					RecoveryCodes: rc,
					Note:          note,
				},
			})
		}

		for _, pk := range passkeys {
			keyRaw := strings.TrimSpace(pk.Key)
			if keyRaw == "" {
				keyRaw = strings.TrimSpace(pk.PrivateKey)
			}
			privPEM, alg, err := NormalizePasskeyPrivateKeyPEM(keyRaw)
			if err != nil {
				continue
			}
			rpID := strings.ToLower(strings.TrimSpace(pk.RPID))
			if rpID == "" && len(hosts) > 0 {
				rpID = hosts[0]
			}
			pkUser := strings.TrimSpace(string(pk.UserName))
			if pkUser == "" {
				pkUser = strings.TrimSpace(string(pk.Username))
			}
			if pkUser == "" {
				pkUser = username
			}
			pkTitle := strings.TrimSpace(item.Title)
			if pkTitle == "" {
				if rpID != "" {
					pkTitle = rpID
				} else {
					pkTitle = "Imported Passkey"
				}
			}
			be := true
			if pk.BackupEligible != nil {
				be = *pk.BackupEligible
			}
			bs := true
			if pk.BackupState != nil {
				bs = *pk.BackupState
			}
			transports := pk.Transports
			if len(transports) == 0 {
				transports = []string{"internal", "hybrid"}
			}
			pkHosts := NormalizeHosts(primaryURL, append(hosts, rpID))
			out = append(out, ArchiveEntry{
				Kind:                   KindPasskey,
				Title:                  pkTitle,
				URL:                    primaryURL,
				Hosts:                  pkHosts,
				Username:               pkUser,
				Tags:                   normalizeStringList(item.Tags),
				AutoApprove:            true,
				PasskeyRPID:            rpID,
				PasskeyRPName:          strings.TrimSpace(pk.RPName),
				PasskeyCredentialID:    strings.TrimSpace(pk.CredentialID),
				PasskeyUserHandle:      strings.TrimSpace(pk.UserHandle),
				PasskeyUserDisplayName: strings.TrimSpace(pk.UserDisplayName),
				PasskeyAlgorithm:       alg,
				PasskeySignCount:       pk.SignCount,
				PasskeyTransports:      transports,
				PasskeyBackupEligible:  be,
				PasskeyBackupState:     bs,
				ExternalSource:         source,
				Secret: SecretPayload{
					PasskeyPrivateKey: privPEM,
					Note:              note,
				},
			})
		}
	}

	if len(out) == 0 {
		return nil, errors.New("no supported credentials found in CXF payload")
	}
	return out, nil
}

func ExportCXF(entries []ArchiveEntry) (string, error) {
	nowUnix := time.Now().UTC().Unix()
	items := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		if e.Kind != KindWebsiteLogin && e.Kind != KindPasskey {
			continue
		}
		var urls []string
		if strings.TrimSpace(e.URL) != "" {
			urls = append(urls, strings.TrimSpace(e.URL))
		}
		for _, h := range e.Hosts {
			u := "https://" + h
			if len(urls) == 0 || urls[0] != u {
				urls = append(urls, u)
			}
		}
		var creds []map[string]any
		switch e.Kind {
		case KindWebsiteLogin:
			if e.Username != "" || e.Secret.Password != "" {
				creds = append(creds, map[string]any{
					"type":     "basic-auth",
					"userName": map[string]any{"fieldType": "string", "value": e.Username},
					"password": map[string]any{"fieldType": "concealed-string", "value": e.Secret.Password},
				})
			}
			if strings.TrimSpace(e.Secret.TOTPSecret) != "" {
				otpType := e.Secret.OTPType
				if otpType == "" {
					otpType = e.OTPType
				}
				otpType = NormalizeOTPType(otpType)
				c := map[string]any{
					"type":   otpType,
					"secret": e.Secret.TOTPSecret,
				}
				if e.Secret.OTPPeriod > 0 {
					c["period"] = e.Secret.OTPPeriod
				}
				if e.Secret.OTPDigits > 0 {
					c["digits"] = e.Secret.OTPDigits
				}
				if e.Secret.OTPAlgorithm != "" {
					c["algorithm"] = strings.ToLower(e.Secret.OTPAlgorithm)
				}
				if otpType == OTPTypeHOTP {
					c["counter"] = e.Secret.OTPCounter
				}
				creds = append(creds, c)
			}
			if len(e.Secret.RecoveryCodes) > 0 {
				creds = append(creds, map[string]any{
					"type":  "recovery-codes",
					"codes": e.Secret.RecoveryCodes,
				})
			}
		case KindPasskey:
			keyB64, err := PasskeyPrivateKeyToBase64URL(e.Secret.PasskeyPrivateKey)
			if err != nil {
				continue
			}
			creds = append(creds, map[string]any{
				"type":            "passkey",
				"credentialId":    e.PasskeyCredentialID,
				"rpId":            e.PasskeyRPID,
				"rpName":          e.PasskeyRPName,
				"userName":        e.Username,
				"userDisplayName": e.PasskeyUserDisplayName,
				"userHandle":      e.PasskeyUserHandle,
				"key":             keyB64,
				"signCount":       e.PasskeySignCount,
				"transports":      e.PasskeyTransports,
				"backupEligible":  e.PasskeyBackupEligible,
				"backupState":     e.PasskeyBackupState,
			})
		}
		if strings.TrimSpace(e.Secret.Note) != "" {
			creds = append(creds, map[string]any{
				"type":    "note",
				"content": map[string]any{"fieldType": "string", "value": e.Secret.Note},
			})
		}
		if len(creds) == 0 {
			continue
		}
		item := map[string]any{
			"id":          e.ID,
			"title":       e.Title,
			"creationAt":  nowUnix,
			"modifiedAt":  nowUnix,
			"credentials": creds,
		}
		if len(urls) > 0 {
			item["scope"] = map[string]any{"urls": urls}
		}
		if len(e.Tags) > 0 {
			item["tags"] = e.Tags
		}
		items = append(items, item)
	}
	doc := map[string]any{
		"version":             map[string]int{"major": 0, "minor": 1},
		"exporterName":        "pebble-vault",
		"exporterDisplayName": "Pebble Vault",
		"timestamp":           nowUnix,
		"accounts": []map[string]any{
			{
				"id":       "pebble-primary",
				"userName": "owner",
				"items":    items,
			},
		},
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return "", err
	}
	return string(append(raw, '\n')), nil
}

func DetectCSVSource(header []string, filename, explicitSource string) string {
	if s := strings.ToLower(strings.TrimSpace(explicitSource)); s != "" {
		return s
	}
	lowerName := strings.ToLower(strings.TrimSpace(filename))
	switch {
	case strings.Contains(lowerName, "icloud") || strings.Contains(lowerName, "apple") || strings.Contains(lowerName, "safari"):
		return "icloud"
	case strings.Contains(lowerName, "edge"):
		return "edge"
	case strings.Contains(lowerName, "chrome"):
		return "chrome"
	case strings.Contains(lowerName, "bitwarden"):
		return "bitwarden"
	case strings.Contains(lowerName, "1password"):
		return "1password"
	}
	has := make(map[string]bool, len(header))
	for _, h := range header {
		has[strings.ToLower(strings.TrimSpace(h))] = true
	}
	if has["otpauth"] && has["title"] && has["notes"] {
		return "icloud"
	}
	if has["login_uri"] && has["login_password"] {
		return "bitwarden"
	}
	if has["name"] && has["url"] && has["username"] && has["password"] {
		return "chrome"
	}
	return "csv"
}

func ParseLoginCSVWithSource(raw, filename, explicitSource string) ([]ArchiveEntry, string, error) {
	cleaned := strings.TrimPrefix(raw, "\xef\xbb\xbf")
	r := csv.NewReader(strings.NewReader(cleaned))
	r.FieldsPerRecord, r.LazyQuotes = -1, true
	header, err := r.Read()
	if err != nil {
		return nil, "", fmt.Errorf("read CSV header: %w", err)
	}
	source := DetectCSVSource(header, filename, explicitSource)
	colIdx := make(map[string]int, len(header))
	for i, h := range header {
		norm := strings.ToLower(strings.TrimSpace(h))
		colIdx[norm] = i
	}
	pickCol := func(row []string, candidates ...string) string {
		for _, c := range candidates {
			if idx, ok := colIdx[c]; ok && idx >= 0 && idx < len(row) {
				if v := strings.TrimSpace(row[idx]); v != "" {
					return v
				}
			}
		}
		return ""
	}
	var out []ArchiveEntry
	for {
		row, rErr := r.Read()
		if errors.Is(rErr, io.EOF) {
			break
		}
		if rErr != nil {
			continue
		}
		rawURL := pickCol(row, "url", "login_uri", "website", "origin", "urls")
		user := pickCol(row, "username", "login_username", "user", "email", "account")
		pass := pickCol(row, "password", "login_password", "secret")
		title := pickCol(row, "name", "title", "service")
		note := pickCol(row, "note", "notes", "comment", "comments", "extra")
		totp := pickCol(row, "totp", "login_totp", "otp", "otpauth")
		recRaw := pickCol(row, "recovery_codes", "recoverycodes", "backup_codes")
		if pass == "" && user == "" && rawURL == "" && totp == "" {
			continue
		}
		hosts := NormalizeHosts(rawURL, nil)
		if title == "" {
			if len(hosts) > 0 {
				title = hosts[0]
			} else if user != "" {
				title = user
			} else {
				title = "Imported Login " + strconv.Itoa(len(out)+1)
			}
		}
		var otpType string
		var otpCounter uint64
		var otpAlg string
		var otpDigits, otpPeriod int
		if totp != "" {
			if cfg, pErr := ParseTOTPSecret(totp); pErr == nil {
				otpType = cfg.Type
				otpCounter = cfg.Counter
				otpAlg = cfg.Alg
				otpDigits = cfg.Digits
				otpPeriod = cfg.Period
			}
		}
		var recoveryCodes []string
		if recRaw != "" {
			recoveryCodes = NormalizeRecoveryCodes(strings.FieldsFunc(recRaw, func(r rune) bool {
				return r == '\n' || r == ';' || r == ','
			}))
		}
		out = append(out, ArchiveEntry{
			Kind:             KindWebsiteLogin,
			Title:            title,
			URL:              rawURL,
			Hosts:            hosts,
			Username:         user,
			AutoApprove:      true,
			OTPType:          otpType,
			OTPCounter:       otpCounter,
			HasRecoveryCodes: len(recoveryCodes) > 0,
			ExternalSource:   source,
			Secret: SecretPayload{
				Password:      pass,
				TOTPSecret:    totp,
				OTPType:       otpType,
				OTPCounter:    otpCounter,
				OTPAlgorithm:  otpAlg,
				OTPDigits:     otpDigits,
				OTPPeriod:     otpPeriod,
				RecoveryCodes: recoveryCodes,
				Note:          note,
			},
		})
	}
	if len(out) == 0 {
		return nil, source, errors.New("no valid login rows found in CSV")
	}
	return out, source, nil
}
