package vault

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

type PasskeyMaterial struct {
	RPID           string
	RPName         string
	CredentialID   string
	UserHandle     string
	Username       string
	DisplayName    string
	Algorithm      int
	Transports     []string
	BackupEligible bool
	BackupState    bool
	PrivateKeyPEM  string
}

type PasskeySummary struct {
	ID           string `json:"id"`
	RPID         string `json:"rpId"`
	CredentialID string `json:"credentialId"`
	Username     string `json:"username,omitempty"`
}

type PasskeyAssertRequest struct {
	ItemID           string `json:"itemId,omitempty"`
	RPID             string `json:"rpId,omitempty"`
	CredentialID     string `json:"credentialId,omitempty"`
	Origin           string `json:"origin,omitempty"`
	Challenge        string `json:"challenge,omitempty"`
	ClientDataHash   string `json:"clientDataHash,omitempty"`
	UserVerification string `json:"userVerification,omitempty"`
}

type PasskeyAssertResponse struct {
	ItemID            string `json:"itemId"`
	RPID              string `json:"rpId"`
	CredentialID      string `json:"credentialId"`
	UserHandle        string `json:"userHandle"`
	AuthenticatorData string `json:"authenticatorData"`
	ClientDataJSON    string `json:"clientDataJSON,omitempty"`
	Signature         string `json:"signature"`
	SignCount         uint32 `json:"signCount"`
}

func GeneratePasskey(rpID, rpName, username, displayName string, alg int) (PasskeyMaterial, error) {
	rpID = strings.ToLower(strings.TrimSpace(rpID))
	if rpID == "" {
		return PasskeyMaterial{}, fmt.Errorf("%w: passkey rpId is required", ErrInvalidInput)
	}
	if alg == 0 {
		alg = COSEAlgES256
	}
	var priv any
	switch alg {
	case COSEAlgES256:
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return PasskeyMaterial{}, fmt.Errorf("generate P-256 passkey: %w", err)
		}
		priv = k
	case COSEAlgEdDSA:
		_, k, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return PasskeyMaterial{}, fmt.Errorf("generate Ed25519 passkey: %w", err)
		}
		priv = k
	default:
		return PasskeyMaterial{}, fmt.Errorf("%w: unsupported passkey COSE algorithm %d (supported: -7 ES256, -8 EdDSA)", ErrInvalidInput, alg)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return PasskeyMaterial{}, fmt.Errorf("marshal passkey PKCS8: %w", err)
	}
	pemBlock := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})

	var credBytes [32]byte
	if _, err := rand.Read(credBytes[:]); err != nil {
		return PasskeyMaterial{}, err
	}
	var userHandleBytes [16]byte
	if _, err := rand.Read(userHandleBytes[:]); err != nil {
		return PasskeyMaterial{}, err
	}
	if strings.TrimSpace(rpName) == "" {
		rpName = rpID
	}
	if strings.TrimSpace(displayName) == "" {
		displayName = strings.TrimSpace(username)
	}
	return PasskeyMaterial{
		RPID:           rpID,
		RPName:         strings.TrimSpace(rpName),
		CredentialID:   base64.RawURLEncoding.EncodeToString(credBytes[:]),
		UserHandle:     base64.RawURLEncoding.EncodeToString(userHandleBytes[:]),
		Username:       strings.TrimSpace(username),
		DisplayName:    strings.TrimSpace(displayName),
		Algorithm:      alg,
		Transports:     []string{"internal", "hybrid"},
		BackupEligible: true,
		BackupState:    true,
		PrivateKeyPEM:  string(pemBlock),
	}, nil
}

func ParsePasskeyPrivateKey(raw string) (crypto.Signer, int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, 0, errors.New("empty passkey private key")
	}
	var der []byte
	var pemType string
	if block, _ := pem.Decode([]byte(trimmed)); block != nil {
		der = block.Bytes
		pemType = block.Type
	} else {
		var err error
		if der, err = base64.RawURLEncoding.DecodeString(trimmed); err != nil {
			if der, err = base64.URLEncoding.DecodeString(trimmed); err != nil {
				if der, err = base64.StdEncoding.DecodeString(trimmed); err != nil {
					return nil, 0, fmt.Errorf("decode passkey private key: %w", err)
				}
			}
		}
	}
	if pemType == "EC PRIVATE KEY" {
		ecKey, err := x509.ParseECPrivateKey(der)
		if err != nil {
			return nil, 0, fmt.Errorf("parse EC passkey private key: %w", err)
		}
		return ecKey, COSEAlgES256, nil
	}
	keyAny, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		if ecKey, ecErr := x509.ParseECPrivateKey(der); ecErr == nil {
			return ecKey, COSEAlgES256, nil
		}
		return nil, 0, fmt.Errorf("parse PKCS8 passkey private key: %w", err)
	}
	switch k := keyAny.(type) {
	case *ecdsa.PrivateKey:
		return k, COSEAlgES256, nil
	case ed25519.PrivateKey:
		return k, COSEAlgEdDSA, nil
	case *rsa.PrivateKey:
		return k, COSEAlgRS256, nil
	default:
		return nil, 0, fmt.Errorf("unsupported passkey private key type %T", keyAny)
	}
}

func NormalizePasskeyPrivateKeyPEM(raw string) (string, int, error) {
	signer, alg, err := ParsePasskeyPrivateKey(raw)
	if err != nil {
		return "", 0, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(signer)
	if err != nil {
		return "", 0, fmt.Errorf("marshal passkey PKCS8: %w", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), alg, nil
}

func PasskeyPrivateKeyToBase64URL(raw string) (string, error) {
	signer, _, err := ParsePasskeyPrivateKey(raw)
	if err != nil {
		return "", err
	}
	der, err := x509.MarshalPKCS8PrivateKey(signer)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(der), nil
}

func OriginMatchesRPID(origin, rpID string) bool {
	rp := strings.ToLower(strings.TrimSpace(rpID))
	orig := strings.TrimSpace(origin)
	if rp == "" || orig == "" {
		return false
	}
	u, err := url.Parse(orig)
	if err != nil || u.Scheme == "" || u.Hostname() == "" {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "https" && !(scheme == "http" && (host == "localhost" || host == "127.0.0.1")) {
		return false
	}
	return host == rp || strings.HasSuffix(host, "."+rp)
}

type webAuthnClientData struct {
	Type        string `json:"type"`
	Challenge   string `json:"challenge"`
	Origin      string `json:"origin"`
	CrossOrigin bool   `json:"crossOrigin"`
}

func BuildPasskeyAssertion(rec StoredRecord, sec SecretPayload, req PasskeyAssertRequest) (PasskeyAssertResponse, uint32, error) {
	if rec.Kind != KindPasskey {
		return PasskeyAssertResponse{}, 0, fmt.Errorf("%w: item is not a passkey", ErrInvalidInput)
	}
	origin := strings.TrimSpace(req.Origin)
	challenge := strings.TrimSpace(req.Challenge)
	rawClientHash := strings.TrimSpace(req.ClientDataHash)
	rpID := strings.ToLower(strings.TrimSpace(rec.PasskeyRPID))
	if reqRP := strings.ToLower(strings.TrimSpace(req.RPID)); reqRP != "" && rpID != "" && reqRP != rpID {
		return PasskeyAssertResponse{}, 0, fmt.Errorf("%w: requested rpId %q does not match passkey rpId %q", ErrInvalidInput, reqRP, rpID)
	}
	if rpID == "" {
		rpID = strings.ToLower(strings.TrimSpace(req.RPID))
	}
	var clientDataBytes []byte
	var clientDataHash [32]byte
	if rawClientHash != "" {
		decoded, decErr := base64.RawURLEncoding.DecodeString(rawClientHash)
		if decErr != nil {
			decoded, decErr = base64.URLEncoding.DecodeString(rawClientHash)
		}
		if decErr != nil || len(decoded) != 32 {
			return PasskeyAssertResponse{}, 0, fmt.Errorf("%w: clientDataHash must be a 32-byte base64url digest", ErrInvalidInput)
		}
		copy(clientDataHash[:], decoded)
		if origin != "" && !OriginMatchesRPID(origin, rpID) {
			return PasskeyAssertResponse{}, 0, fmt.Errorf("%w: origin %q is not valid for rpId %q", ErrInvalidInput, origin, rpID)
		}
	} else {
		if origin == "" {
			return PasskeyAssertResponse{}, 0, fmt.Errorf("%w: origin is required", ErrInvalidInput)
		}
		if challenge == "" {
			return PasskeyAssertResponse{}, 0, fmt.Errorf("%w: challenge is required", ErrInvalidInput)
		}
		if !OriginMatchesRPID(origin, rpID) {
			return PasskeyAssertResponse{}, 0, fmt.Errorf("%w: origin %q is not valid for rpId %q", ErrInvalidInput, origin, rpID)
		}
		var mErr error
		clientDataBytes, mErr = json.Marshal(webAuthnClientData{
			Type:        "webauthn.get",
			Challenge:   challenge,
			Origin:      origin,
			CrossOrigin: false,
		})
		if mErr != nil {
			return PasskeyAssertResponse{}, 0, mErr
		}
		clientDataHash = sha256.Sum256(clientDataBytes)
	}
	signer, detectedAlg, err := ParsePasskeyPrivateKey(sec.PasskeyPrivateKey)
	if err != nil {
		return PasskeyAssertResponse{}, 0, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}

	nextCount := rec.PasskeySignCount + 1
	rpHash := sha256.Sum256([]byte(rpID))
	var flags byte = 0x01 // UP (User Present)
	if !strings.EqualFold(strings.TrimSpace(req.UserVerification), "discouraged") {
		flags |= 0x04 // UV (User Verified)
	}
	if rec.PasskeyBackupEligible {
		flags |= 0x08 // BE
	}
	if rec.PasskeyBackupState {
		flags |= 0x10 // BS
	}
	authData := make([]byte, 37)
	copy(authData[0:32], rpHash[:])
	authData[32] = flags
	binary.BigEndian.PutUint32(authData[33:37], nextCount)

	signedPayload := make([]byte, 0, len(authData)+len(clientDataHash))
	signedPayload = append(signedPayload, authData...)
	signedPayload = append(signedPayload, clientDataHash[:]...)

	var sig []byte
	switch k := signer.(type) {
	case *ecdsa.PrivateKey:
		digest := sha256.Sum256(signedPayload)
		sig, err = ecdsa.SignASN1(rand.Reader, k, digest[:])
	case ed25519.PrivateKey:
		sig = ed25519.Sign(k, signedPayload)
	case *rsa.PrivateKey:
		digest := sha256.Sum256(signedPayload)
		sig, err = rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA256, digest[:])
	default:
		return PasskeyAssertResponse{}, 0, fmt.Errorf("unsupported passkey signer algorithm %d", detectedAlg)
	}
	if err != nil {
		return PasskeyAssertResponse{}, 0, fmt.Errorf("sign passkey assertion: %w", err)
	}

	var clientDataB64 string
	if len(clientDataBytes) > 0 {
		clientDataB64 = base64.RawURLEncoding.EncodeToString(clientDataBytes)
	}
	return PasskeyAssertResponse{
		ItemID:            rec.ID,
		RPID:              rpID,
		CredentialID:      rec.PasskeyCredentialID,
		UserHandle:        rec.PasskeyUserHandle,
		AuthenticatorData: base64.RawURLEncoding.EncodeToString(authData),
		ClientDataJSON:    clientDataB64,
		Signature:         base64.RawURLEncoding.EncodeToString(sig),
		SignCount:         nextCount,
	}, nextCount, nil
}
