import CryptoKit
import Foundation
import SwiftUI

enum OwnerAuthHeader {
    static let ownerPIN = "X-Pebble-Owner-PIN"
    static let mode = "X-Pebble-Owner-Auth-Mode"
    static let method = "X-Pebble-Owner-Auth-Method"
    static let verifiedAt = "X-Pebble-Owner-Auth-Verified-At"
    static let nonce = "X-Pebble-Owner-Auth-Nonce"
    static let action = "X-Pebble-Owner-Auth-Action"
    static let proof = "X-Pebble-Owner-Auth-Proof"

    static let modeOnDevice = "on_device"
    static let requestTimeout: TimeInterval = 65
}

enum OwnerAuthAction: String, Sendable, CaseIterable {
    case meshJoinApprove = "mesh_join_approve"
    case meshDeviceRevoke = "mesh_device_revoke"
    case clusterHostRemove = "cluster_host_remove"
    case vaultConfig = "vault_config"
    case vaultExport = "vault_export"
    case vaultBrowserImport = "vault_browser_import"
}

enum LocalOwnerAuthOutcome: Sendable, Equatable {
    case verified(method: String, verifiedAt: Date)
    case cancelled
    case unavailable(String)
    case locked(String)
    case failed(String)
}

enum OwnerAuthProofBuilder {
    private static let rfc3339Lock = NSLock()
    private static let rfc3339Formatter: ISO8601DateFormatter = {
        let fmt = ISO8601DateFormatter()
        fmt.timeZone = TimeZone(secondsFromGMT: 0)
        fmt.formatOptions = [.withInternetDateTime]
        return fmt
    }()

    static func formatVerifiedAtRFC3339(_ date: Date) -> String {
        let unixSec = Int64(date.timeIntervalSince1970)
        let canonical = Date(timeIntervalSince1970: TimeInterval(unixSec))
        rfc3339Lock.lock()
        defer { rfc3339Lock.unlock() }
        return rfc3339Formatter.string(from: canonical)
    }

    static func computeOnDeviceProof(
        secret: String,
        deviceId: String,
        action: String,
        method: String,
        verifiedAt: Date,
        nonce: String
    ) -> String {
        let unixSec = Int64(verifiedAt.timeIntervalSince1970)
        let payload = [
            "pebble-owner-auth-v1",
            deviceId.trimmingCharacters(in: .whitespacesAndNewlines),
            action.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(),
            method.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(),
            String(unixSec),
            nonce.trimmingCharacters(in: .whitespacesAndNewlines),
        ].joined(separator: "\n")
        let key = SymmetricKey(data: Data(secret.utf8))
        let digest = HMAC<SHA256>.authenticationCode(for: Data(payload.utf8), using: key)
        return digest.map { String(format: "%02x", $0) }.joined()
    }

    static func buildOnDeviceHeaders(
        action: OwnerAuthAction,
        method: String,
        verifiedAt: Date = Date(),
        nonce: String = randomHexNonce(16),
        deviceId: String? = nil,
        secret: String? = nil
    ) -> [String: String] {
        let cleanMethod = method.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let cleanNonce = nonce.trimmingCharacters(in: .whitespacesAndNewlines)
        var headers: [String: String] = [
            OwnerAuthHeader.mode: OwnerAuthHeader.modeOnDevice,
            OwnerAuthHeader.method: cleanMethod,
            OwnerAuthHeader.verifiedAt: formatVerifiedAtRFC3339(verifiedAt),
            OwnerAuthHeader.action: action.rawValue,
        ]
        if !cleanNonce.isEmpty {
            headers[OwnerAuthHeader.nonce] = cleanNonce
        }
        let cleanDeviceId = (deviceId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanSecret = (secret ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanDeviceId.isEmpty && !cleanSecret.isEmpty {
            headers[OwnerAuthHeader.proof] = computeOnDeviceProof(
                secret: cleanSecret,
                deviceId: cleanDeviceId,
                action: action.rawValue,
                method: cleanMethod,
                verifiedAt: verifiedAt,
                nonce: cleanNonce
            )
        }
        return headers
    }
}

enum OwnerAuthErrorMapper {
    static func formatCooldown(_ seconds: Int) -> String {
        let clamped = max(1, seconds)
        if clamped >= 60 {
            let mins = (clamped + 59) / 60
            return "\(mins)m"
        }
        return "\(clamped)s"
    }

    static func localizedMessage(for error: HubError, translate t: (String, [String: Any]) -> String = { L.t($0, $1) }) -> String? {
        switch error.code {
        case HubError.codeOwnerAuthCancelled:
            return t("ownerAuthCancelled", [:])
        case HubError.codeOwnerAuthTimeout:
            return t("ownerAuthTimeout", [:])
        case HubError.codeOwnerAuthFailed:
            return t("ownerAuthFailed", [:])
        case HubError.codeOwnerAuthUnavailable:
            return t("ownerAuthUnavailable", [:])
        case HubError.codeOwnerAuthLocked:
            if let retrySec = error.retryAfterSec, retrySec > 0 {
                return t("ownerAuthLockedRetry", ["time": formatCooldown(retrySec)])
            }
            return t("ownerAuthLocked", [:])
        case HubError.codeOwnerAuthPINRequired:
            return t("ownerAuthPinRequired", [:])
        case HubError.codeOwnerAuthInvalidPIN:
            return t("ownerAuthInvalidPin", [:])
        case HubError.codeOwnerAuthDeviceVerificationRequired:
            return t("ownerAuthDeviceVerificationRequired", [:])
        case HubError.codeOwnerAuthUntrustedCaller:
            return t("ownerAuthUntrustedCaller", [:])
        default:
            return nil
        }
    }

    static func errorFromLocalOutcome(_ outcome: LocalOwnerAuthOutcome, translate t: (String, [String: Any]) -> String = { L.t($0, $1) }) -> HubError? {
        switch outcome {
        case .verified:
            return nil
        case .cancelled:
            return HubError(message: t("ownerAuthCancelled", [:]), status: 403, code: HubError.codeOwnerAuthCancelled)
        case .locked(let detail):
            return HubError(message: t("ownerAuthLocked", [:]), status: 403, code: HubError.codeOwnerAuthLocked, detail: detail.isEmpty ? nil : detail)
        case .unavailable(let detail):
            return HubError(message: t("ownerAuthUnavailable", [:]), status: 403, code: HubError.codeOwnerAuthUnavailable, detail: detail.isEmpty ? nil : detail)
        case .failed(let detail):
            return HubError(message: t("ownerAuthFailed", [:]), status: 403, code: HubError.codeOwnerAuthFailed, detail: detail.isEmpty ? nil : detail)
        }
    }
}

enum OwnerPINPromptScope: Hashable, Sendable {
    case global
    case joinApproval
    case peerDetail
    case vaultExport
    case vaultImport
    case settings
}

struct OwnerPINPromptState: Identifiable, Equatable {
    let id: UUID
    let scope: OwnerPINPromptScope
    let reason: String
    let errorMessage: String
}

enum OwnerAuthRoutingPolicy {
    static func shouldUseOnDevice(
        canHostLocalDesktop: Bool,
        managedMode: Bool,
        managedIsRemote: Bool,
        isTailcat: Bool,
        isTailscale: Bool,
        effectiveClientSameHost: Bool?,
        baseURL: String,
        authToken: String,
        peerId: String? = nil
    ) -> Bool {
        if !canHostLocalDesktop {
            return true
        }
        let trimmedToken = authToken.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmedToken.hasPrefix("pbd_") {
            return true
        }
        if managedMode {
            return managedIsRemote
        }
        if isTailcat || isTailscale {
            return true
        }
        if let sameHost = effectiveClientSameHost {
            return !sameHost
        }
        let trimmedBase = baseURL.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedBase.isEmpty && !DesktopTargetResolver.isLoopbackURL(trimmedBase) {
            return true
        }
        return false
    }
}

extension HubStore {
    func shouldUseOnDeviceOwnerAuth(peerId: String? = nil) -> Bool {
        OwnerAuthRoutingPolicy.shouldUseOnDevice(
            canHostLocalDesktop: platformCanHostLocalDesktop,
            managedMode: managedMode,
            managedIsRemote: managedIsRemote,
            isTailcat: isTailcat,
            isTailscale: isTailscale,
            effectiveClientSameHost: effectiveClientSameHost,
            baseURL: baseURL,
            authToken: authToken,
            peerId: peerId
        )
    }

    func requestOwnerPIN(scope: OwnerPINPromptScope, reason: String, errorMessage: String = "") async -> String? {
        if Task.isCancelled { return nil }
        if let existing = pendingOwnerPINPrompt {
            cancelPendingOwnerPINPrompt(id: existing.id)
        }
        let promptId = UUID()
        return await withTaskCancellationHandler {
            await withCheckedContinuation { continuation in
                pendingOwnerPINPrompt = OwnerPINPromptState(
                    id: promptId,
                    scope: scope,
                    reason: reason,
                    errorMessage: errorMessage
                )
                ownerPINContinuation = continuation
            }
        } onCancel: {
            Task { @MainActor [weak self] in
                self?.cancelPendingOwnerPINPrompt(id: promptId)
            }
        }
    }

    func submitPendingOwnerPIN(_ pin: String) {
        let trimmed = pin.trimmingCharacters(in: .whitespacesAndNewlines)
        let cont = ownerPINContinuation
        ownerPINContinuation = nil
        pendingOwnerPINPrompt = nil
        cont?.resume(returning: trimmed.isEmpty ? nil : trimmed)
    }

    func cancelPendingOwnerPINPrompt(id: UUID? = nil, scope: OwnerPINPromptScope? = nil) {
        if let id, pendingOwnerPINPrompt?.id != id { return }
        if let scope, pendingOwnerPINPrompt?.scope != scope { return }
        let cont = ownerPINContinuation
        ownerPINContinuation = nil
        pendingOwnerPINPrompt = nil
        cont?.resume(returning: nil)
    }

    func performOwnerAuthorized<T>(
        action: OwnerAuthAction,
        reason: String,
        pinScope: OwnerPINPromptScope = .global,
        peerId: String? = nil,
        _ execute: (_ headers: [String: String]) async throws -> T
    ) async throws -> T {
        try Task.checkCancellation()
        var headers: [String: String] = [:]
        var didOnDeviceVerify = false

        if shouldUseOnDeviceOwnerAuth(peerId: peerId) {
            let outcome = await platformEvaluateOwnerAuth(reason: reason)
            try Task.checkCancellation()
            switch outcome {
            case let .verified(method, verifiedAt):
                headers = OwnerAuthProofBuilder.buildOnDeviceHeaders(
                    action: action,
                    method: method,
                    verifiedAt: verifiedAt
                )
                didOnDeviceVerify = true
            default:
                if let err = OwnerAuthErrorMapper.errorFromLocalOutcome(outcome, translate: { self.t($0, $1) }) {
                    throw err
                }
                throw HubError(message: t("ownerAuthFailed"), status: 403, code: HubError.codeOwnerAuthFailed)
            }
        }

        do {
            return try await execute(headers)
        } catch let hubErr as HubError {
            if hubErr.requiresOnDeviceOwnerAuth && !didOnDeviceVerify {
                let outcome = await platformEvaluateOwnerAuth(reason: reason)
                try Task.checkCancellation()
                switch outcome {
                case let .verified(method, verifiedAt):
                    let retryHeaders = OwnerAuthProofBuilder.buildOnDeviceHeaders(
                        action: action,
                        method: method,
                        verifiedAt: verifiedAt
                    )
                    return try await execute(retryHeaders)
                default:
                    if let err = OwnerAuthErrorMapper.errorFromLocalOutcome(outcome, translate: { self.t($0, $1) }) {
                        throw err
                    }
                    throw hubErr
                }
            }

            if hubErr.requiresOwnerPIN {
                var currentErr = hubErr
                for _ in 0..<3 {
                    try Task.checkCancellation()
                    let errHint = currentErr.code == HubError.codeOwnerAuthInvalidPIN ? t("ownerAuthInvalidPin") : ""
                    guard let pin = await requestOwnerPIN(scope: pinScope, reason: reason, errorMessage: errHint) else {
                        throw HubError(message: t("ownerAuthCancelled"), status: 403, code: HubError.codeOwnerAuthCancelled)
                    }
                    do {
                        return try await execute([OwnerAuthHeader.ownerPIN: pin])
                    } catch let retryErr as HubError where retryErr.code == HubError.codeOwnerAuthInvalidPIN {
                        currentErr = retryErr
                        continue
                    }
                }
                throw currentErr
            }

            throw hubErr
        }
    }
}

private struct OwnerPINPromptAlertModifier: ViewModifier {
    @Environment(HubStore.self) private var hub
    let scope: OwnerPINPromptScope
    @State private var pinDraft = ""

    private var activePrompt: OwnerPINPromptState? {
        guard let prompt = hub.pendingOwnerPINPrompt, prompt.scope == scope else { return nil }
        return prompt
    }

    private var isPresentedBinding: Binding<Bool> {
        Binding(
            get: { activePrompt != nil },
            set: { next in
                if !next, let prompt = activePrompt {
                    pinDraft = ""
                    hub.cancelPendingOwnerPINPrompt(id: prompt.id)
                }
            }
        )
    }

    func body(content: Content) -> some View {
        content
            .alert(
                hub.t("ownerAuthPinTitle"),
                isPresented: isPresentedBinding,
                presenting: activePrompt
            ) { prompt in
                SecureField(hub.t("ownerAuthPinPlaceholder"), text: $pinDraft)
                Button(hub.t("cancel"), role: .cancel) {
                    pinDraft = ""
                    hub.cancelPendingOwnerPINPrompt(id: prompt.id)
                }
                Button(hub.t("ownerAuthPinConfirm")) {
                    let submitted = pinDraft
                    pinDraft = ""
                    hub.submitPendingOwnerPIN(submitted)
                }
            } message: { prompt in
                if prompt.errorMessage.isEmpty {
                    Text(prompt.reason.isEmpty ? hub.t("ownerAuthPinRequired") : prompt.reason)
                } else {
                    Text("\(prompt.errorMessage)\n\(prompt.reason)")
                }
            }
            .onChange(of: activePrompt?.id) { _, _ in
                pinDraft = ""
            }
            .onDisappear {
                pinDraft = ""
                hub.cancelPendingOwnerPINPrompt(scope: scope)
            }
    }
}

extension View {
    func ownerPINPromptAlert(scope: OwnerPINPromptScope) -> some View {
        modifier(OwnerPINPromptAlertModifier(scope: scope))
    }
}
