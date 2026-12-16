use data_encoding::BASE32_NOPAD;
use hmac::{Hmac, Mac};
use sha1::Sha1;
use sha2::{Sha256, Sha512};
use subtle::ConstantTimeEq;
use url::Url;
use zeroize::{Zeroize, ZeroizeOnDrop};

use crate::VaultError;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum TotpAlgorithm {
    Sha1,
    Sha256,
    Sha512,
}

#[derive(Clone, Debug, Zeroize, ZeroizeOnDrop)]
pub struct TotpConfig {
    pub secret: Vec<u8>,
    #[zeroize(skip)]
    pub digits: u32,
    #[zeroize(skip)]
    pub period: u64,
    #[zeroize(skip)]
    pub algorithm: TotpAlgorithm,
}

/// Parses either a raw Base32 secret or an `otpauth://totp/...` URI matching Go `ParseTOTPSecret`.
pub fn parse_totp_secret(raw: &str) -> Result<TotpConfig, VaultError> {
    let s = raw.trim();
    if s.is_empty() {
        return Err(VaultError::InvalidInput("empty TOTP secret".into()));
    }
    let mut digits = 6u32;
    let mut period = 30u64;
    let mut algorithm = TotpAlgorithm::Sha1;
    let mut secret_b32 = s.to_string();

    if s.to_ascii_lowercase().starts_with("otpauth://") {
        let u = Url::parse(s)
            .map_err(|e| VaultError::InvalidInput(format!("invalid otpauth URI: {e}")))?;
        secret_b32.clear();
        for (k, v) in u.query_pairs() {
            match k.as_ref() {
                "secret" => secret_b32 = v.into_owned(),
                "digits" => {
                    if let Ok(d) = v.trim().parse::<u32>() {
                        if matches!(d, 6 | 7 | 8) {
                            digits = d;
                        }
                    }
                }
                "period" => {
                    if let Ok(p) = v.trim().parse::<u64>() {
                        if (1..=300).contains(&p) {
                            period = p;
                        }
                    }
                }
                "algorithm" => match v.trim().to_ascii_uppercase().as_str() {
                    "SHA1" => algorithm = TotpAlgorithm::Sha1,
                    "SHA256" => algorithm = TotpAlgorithm::Sha256,
                    "SHA512" => algorithm = TotpAlgorithm::Sha512,
                    _ => {}
                },
                _ => {}
            }
        }
    }

    let cleaned: String = secret_b32
        .trim()
        .chars()
        .filter(|&c| c != ' ' && c != '-' && c != '=')
        .map(|c| c.to_ascii_uppercase())
        .collect();
    if cleaned.is_empty() {
        return Err(VaultError::InvalidInput("missing TOTP Base32 secret".into()));
    }
    let secret = BASE32_NOPAD
        .decode(cleaned.as_bytes())
        .map_err(|e| VaultError::InvalidInput(format!("invalid Base32 TOTP secret: {e}")))?;
    if secret.is_empty() {
        return Err(VaultError::InvalidInput("empty decoded TOTP secret".into()));
    }

    Ok(TotpConfig {
        secret,
        digits,
        period,
        algorithm,
    })
}

/// Generates an RFC 6238 TOTP code and remaining seconds in the current window for `unix_sec`.
pub fn generate_totp(raw_secret: &str, unix_sec: i64) -> Result<(String, u64), VaultError> {
    let cfg = parse_totp_secret(raw_secret)?;
    generate_totp_from_config(&cfg, unix_sec)
}

pub fn generate_totp_from_config(cfg: &TotpConfig, unix_sec: i64) -> Result<(String, u64), VaultError> {
    if cfg.period == 0 {
        return Err(VaultError::InvalidInput("TOTP period must be > 0".into()));
    }
    if !(6..=8).contains(&cfg.digits) {
        return Err(VaultError::InvalidInput(format!(
            "TOTP digits must be between 6 and 8 (got {})",
            cfg.digits
        )));
    }
    if cfg.secret.is_empty() {
        return Err(VaultError::InvalidInput("empty TOTP secret".into()));
    }
    let ts = unix_sec.max(0) as u64;
    let counter = ts / cfg.period;
    let remaining = cfg.period - (ts % cfg.period);
    let msg = counter.to_be_bytes();

    let sum: Vec<u8> = match cfg.algorithm {
        TotpAlgorithm::Sha1 => {
            let mut mac = Hmac::<Sha1>::new_from_slice(&cfg.secret)
                .map_err(|e| VaultError::Crypto(e.to_string()))?;
            mac.update(&msg);
            mac.finalize().into_bytes().to_vec()
        }
        TotpAlgorithm::Sha256 => {
            let mut mac = Hmac::<Sha256>::new_from_slice(&cfg.secret)
                .map_err(|e| VaultError::Crypto(e.to_string()))?;
            mac.update(&msg);
            mac.finalize().into_bytes().to_vec()
        }
        TotpAlgorithm::Sha512 => {
            let mut mac = Hmac::<Sha512>::new_from_slice(&cfg.secret)
                .map_err(|e| VaultError::Crypto(e.to_string()))?;
            mac.update(&msg);
            mac.finalize().into_bytes().to_vec()
        }
    };

    let offset = (sum[sum.len() - 1] & 0x0f) as usize;
    let bin_code = (((sum[offset] & 0x7f) as u32) << 24)
        | ((sum[offset + 1] as u32) << 16)
        | ((sum[offset + 2] as u32) << 8)
        | (sum[offset + 3] as u32);
    let modulus = 10u32.pow(cfg.digits);
    let otp = bin_code % modulus;
    let width = cfg.digits as usize;
    Ok((format!("{otp:0width$}"), remaining))
}

/// Verifies a TOTP code against `unix_sec` allowing `±skew_steps` time-step drift.
pub fn verify_totp(
    raw_secret: &str,
    code: &str,
    unix_sec: i64,
    skew_steps: i64,
) -> Result<bool, VaultError> {
    let cfg = parse_totp_secret(raw_secret)?;
    let candidate = code.trim();
    if candidate.len() != cfg.digits as usize {
        return Ok(false);
    }
    let skew = skew_steps.unsigned_abs();
    if skew > 60 {
        return Err(VaultError::InvalidInput(
            "TOTP skew_steps exceeds maximum supported range".into(),
        ));
    }
    let period = cfg.period as i128;
    let skew_i128 = skew as i128;
    let base_ts = unix_sec as i128;
    for delta in -skew_i128..=skew_i128 {
        let ts = base_ts.saturating_add(delta.saturating_mul(period));
        if ts < 0 || ts > i64::MAX as i128 {
            continue;
        }
        let (expected, _) = generate_totp_from_config(&cfg, ts as i64)?;
        if bool::from(candidate.as_bytes().ct_eq(expected.as_bytes())) {
            return Ok(true);
        }
    }
    Ok(false)
}

#[cfg(test)]
mod tests {
    use super::*;

    /// RFC 6238 Appendix B official test vectors (8 digits, 30s period).
    #[test]
    fn rfc6238_appendix_b_vectors() {
        let sha1_seed = b"12345678901234567890";
        let sha256_seed = b"12345678901234567890123456789012";
        let sha512_seed = b"1234567890123456789012345678901234567890123456789012345678901234";

        let cases: &[(i64, &str, &str, &str)] = &[
            (59, "94287082", "46119246", "90693936"),
            (1_111_111_109, "07081804", "68084774", "25091201"),
            (1_111_111_111, "14050471", "67062674", "99943326"),
            (1_234_567_890, "89005924", "91819424", "93441116"),
            (2_000_000_000, "69279037", "90698825", "38618901"),
            (20_000_000_000, "65353130", "77737706", "47863826"),
        ];

        for &(ts, exp_sha1, exp_sha256, exp_sha512) in cases {
            let uri1 = format!(
                "otpauth://totp/RFC:test?secret={}&digits=8&period=30&algorithm=SHA1",
                BASE32_NOPAD.encode(sha1_seed)
            );
            let uri256 = format!(
                "otpauth://totp/RFC:test?secret={}&digits=8&period=30&algorithm=SHA256",
                BASE32_NOPAD.encode(sha256_seed)
            );
            let uri512 = format!(
                "otpauth://totp/RFC:test?secret={}&digits=8&period=30&algorithm=SHA512",
                BASE32_NOPAD.encode(sha512_seed)
            );

            assert_eq!(generate_totp(&uri1, ts).unwrap().0, exp_sha1);
            assert_eq!(generate_totp(&uri256, ts).unwrap().0, exp_sha256);
            assert_eq!(generate_totp(&uri512, ts).unwrap().0, exp_sha512);
            assert!(verify_totp(&uri256, exp_sha256, ts, 0).unwrap());
            assert!(verify_totp(&uri256, exp_sha256, ts + 30, 1).unwrap());
            assert!(!verify_totp(&uri256, "00000000", ts, 1).unwrap());
        }
    }

    #[test]
    fn validates_config_bounds_and_skew_overflow() {
        let bad_period = TotpConfig {
            secret: b"12345678901234567890".to_vec(),
            digits: 6,
            period: 0,
            algorithm: TotpAlgorithm::Sha1,
        };
        assert!(generate_totp_from_config(&bad_period, 59).is_err());

        let bad_digits_low = TotpConfig {
            secret: b"12345678901234567890".to_vec(),
            digits: 5,
            period: 30,
            algorithm: TotpAlgorithm::Sha1,
        };
        assert!(generate_totp_from_config(&bad_digits_low, 59).is_err());

        let bad_digits_high = TotpConfig {
            secret: b"12345678901234567890".to_vec(),
            digits: 9,
            period: 30,
            algorithm: TotpAlgorithm::Sha1,
        };
        assert!(generate_totp_from_config(&bad_digits_high, 59).is_err());

        // skew_steps = i64::MIN must not panic with overflow
        assert!(verify_totp("JBSWY3DPEHPK3PXP", "123456", 59, i64::MIN).is_err());
    }
}
