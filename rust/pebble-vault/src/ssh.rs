use rand::rngs::OsRng;
use ssh_key::private::PrivateKey;
use ssh_key::{Algorithm, HashAlg, LineEnding};
use zeroize::{Zeroize, ZeroizeOnDrop};

use crate::VaultError;

#[derive(Clone, Debug, Zeroize, ZeroizeOnDrop)]
pub struct SshKeyPair {
    pub private_key_pem: String,
    #[zeroize(skip)]
    pub public_authorized_key: String,
    #[zeroize(skip)]
    pub fingerprint: String,
    #[zeroize(skip)]
    pub algorithm: String,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct ParsedSshKey {
    pub public_authorized_key: String,
    pub fingerprint: String,
    pub algorithm: String,
}

/// Generates an OpenSSH Ed25519 keypair matching Go `GenerateEd25519SSHKey`.
pub fn generate_ed25519_ssh_key(comment: &str) -> Result<SshKeyPair, VaultError> {
    let comment = comment.trim();
    let mut priv_key = PrivateKey::random(&mut OsRng, Algorithm::Ed25519)
        .map_err(|e| VaultError::Crypto(format!("generate Ed25519 SSH key: {e}")))?;
    if !comment.is_empty() {
        priv_key.set_comment(comment);
    }
    let priv_pem = priv_key
        .to_openssh(LineEnding::LF)
        .map_err(|e| VaultError::Crypto(format!("marshal OpenSSH private key: {e}")))?
        .to_string();

    let pub_key = priv_key.public_key();
    let mut auth_line = pub_key
        .to_openssh()
        .map_err(|e| VaultError::Crypto(format!("marshal OpenSSH public key: {e}")))?;
    if !comment.is_empty() && !auth_line.ends_with(comment) {
        auth_line.push(' ');
        auth_line.push_str(comment);
    }
    auth_line.push('\n');

    let fingerprint = pub_key.fingerprint(HashAlg::Sha256).to_string();
    let algorithm = pub_key.algorithm().as_str().to_string();

    Ok(SshKeyPair {
        private_key_pem: priv_pem,
        public_authorized_key: auth_line,
        fingerprint,
        algorithm,
    })
}

/// Parses an OpenSSH private key PEM (optionally encrypted with `passphrase`),
/// returning the authorized_keys public line, SHA256 fingerprint, and algorithm.
pub fn parse_ssh_private_key(priv_pem: &str, passphrase: &str) -> Result<ParsedSshKey, VaultError> {
    let trimmed = priv_pem.trim();
    if trimmed.is_empty() {
        return Err(VaultError::InvalidInput("SSH private key is empty".into()));
    }
    let mut key = PrivateKey::from_openssh(trimmed)
        .map_err(|e| VaultError::InvalidInput(format!("parse SSH private key: {e}")))?;
    if key.is_encrypted() {
        if passphrase.is_empty() {
            return Err(VaultError::PassphraseNeeded);
        }
        key = key
            .decrypt(passphrase.as_bytes())
            .map_err(|e| VaultError::InvalidInput(format!("decrypt SSH private key: {e}")))?;
    }
    let pub_key = key.public_key();
    let auth_line = format!(
        "{}\n",
        pub_key
            .to_openssh()
            .map_err(|e| VaultError::Crypto(format!("marshal SSH public key: {e}")))?
            .trim()
    );
    Ok(ParsedSshKey {
        public_authorized_key: auth_line,
        fingerprint: pub_key.fingerprint(HashAlg::Sha256).to_string(),
        algorithm: pub_key.algorithm().as_str().to_string(),
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn ed25519_ssh_keypair_generate_and_parse_roundtrip() {
        let kp = generate_ed25519_ssh_key("pebble-vault-test").unwrap();
        assert!(kp
            .private_key_pem
            .starts_with("-----BEGIN OPENSSH PRIVATE KEY-----"));
        assert!(kp.public_authorized_key.starts_with("ssh-ed25519 "));
        assert!(kp.public_authorized_key.contains("pebble-vault-test"));
        assert!(kp.fingerprint.starts_with("SHA256:"));
        assert_eq!(kp.algorithm, "ssh-ed25519");

        let parsed = parse_ssh_private_key(&kp.private_key_pem, "").unwrap();
        assert_eq!(parsed.fingerprint, kp.fingerprint);
        assert_eq!(parsed.algorithm, "ssh-ed25519");
        assert!(parsed.public_authorized_key.starts_with("ssh-ed25519 "));
    }
}
