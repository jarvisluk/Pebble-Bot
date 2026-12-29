import Foundation

enum VaultManualMergeBlockReason: Equatable, Sendable {
    case crossKind
    case protectedConflict
}

struct VaultManualMergeCheckResult: Equatable, Sendable {
    var allowed: Bool
    var reason: VaultManualMergeBlockReason? = nil
}

enum VaultDedupHelpers {
    typealias TranslateFn = (_ key: String, _ vars: [String: Any]) -> String

    static func effectiveSubkind(kind: String, subkind: String?) -> String {
        guard kind == "system_key" else { return "" }
        return subkind == "os_password" ? "os_password" : "api_env"
    }

    static func isSameMergeType(_ a: VaultItemSummary, _ b: VaultItemSummary) -> Bool {
        a.kind == b.kind && effectiveSubkind(kind: a.kind, subkind: a.subkind) == effectiveSubkind(kind: b.kind, subkind: b.subkind)
    }

    static func canSelectForManualMerge(
        item: VaultItemSummary,
        selectedItems: [VaultItemSummary],
        protectedItemIds: [String: String] = [:]
    ) -> VaultManualMergeCheckResult {
        if selectedItems.isEmpty { return VaultManualMergeCheckResult(allowed: true) }
        if selectedItems.contains(where: { $0.id == item.id }) { return VaultManualMergeCheckResult(allowed: true) }

        if !isSameMergeType(selectedItems[0], item) {
            return VaultManualMergeCheckResult(allowed: false, reason: .crossKind)
        }

        let candidateSlot = (protectedItemIds[item.id] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !candidateSlot.isEmpty {
            for sel in selectedItems {
                let selSlot = (protectedItemIds[sel.id] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                if selSlot.isEmpty { continue }
                if selSlot != candidateSlot || candidateSlot.hasPrefix("managed:") {
                    return VaultManualMergeCheckResult(allowed: false, reason: .protectedConflict)
                }
            }
        }
        return VaultManualMergeCheckResult(allowed: true)
    }

    static func pickDefaultWinnerId(
        items: [VaultItemSummary],
        recommendedWinnerId: String? = nil,
        protectedItemIds: [String: String] = [:],
        boundRefCounts: [String: Int] = [:]
    ) -> String {
        guard let first = items.first else { return "" }
        let idSet = Set(items.map(\.id))

        let protectedItems = items.filter { !(protectedItemIds[$0.id] ?? "").isEmpty }
        if protectedItems.count == 1 {
            return protectedItems[0].id
        }
        if protectedItems.count > 1,
           let recommendedWinnerId,
           protectedItems.contains(where: { $0.id == recommendedWinnerId }) {
            return recommendedWinnerId
        }
        if let recommendedWinnerId, idSet.contains(recommendedWinnerId) {
            return recommendedWinnerId
        }
        var best = first
        var bestRefs = boundRefCounts[best.id] ?? 0
        for cur in items.dropFirst() {
            let refs = boundRefCounts[cur.id] ?? 0
            if refs > bestRefs {
                best = cur
                bestRefs = refs
            }
        }
        return best.id
    }

    static func lockedProtectedWinnerId(
        items: [VaultItemSummary],
        protectedItemIds: [String: String] = [:]
    ) -> String? {
        let protectedItems = items.filter { !(protectedItemIds[$0.id] ?? "").isEmpty }
        if protectedItems.count == 1 { return protectedItems[0].id }
        return nil
    }

    static func buildInitialFieldSelections(fieldDiffs: [VaultFieldDiff]) -> [String: String] {
        var out: [String: String] = [:]
        for fd in fieldDiffs where fd.conflict {
            let src = (fd.defaultSource ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !src.isEmpty {
                out[fd.field] = src
            }
        }
        return out
    }

    static func formatErrorCode(_ code: String, fallbackMessage: String, translate t: TranslateFn) -> String {
        switch code {
        case "vault_cross_kind_merge":
            return t("vaultErrCrossKind", [:])
        case "vault_system_managed_protected":
            return t("vaultErrSystemProtected", [:])
        case "vault_unresolved_conflict":
            return t("vaultErrUnresolvedConflict", [:])
        default:
            return fallbackMessage
        }
    }

    private static let matchReasonKeys: [String: String] = [
        "same_domain_and_username": "vaultDedupReasonDomainUser",
        "same_domain_and_title": "vaultDedupReasonDomainTitle",
        "same_os_account_and_node": "vaultDedupReasonOsNode",
        "same_env_key_and_node": "vaultDedupReasonEnvNode",
        "same_ssh_fingerprint": "vaultDedupReasonSshFp",
        "same_ssh_host_and_user": "vaultDedupReasonSshHostUser",
        "same_passkey_credential": "vaultDedupReasonPasskeyCred",
        "same_passkey_rp_and_user": "vaultDedupReasonPasskeyRpUser",
        "same_personal_info_title": "vaultDedupReasonPersonalTitle",
    ]

    static func formatMatchReason(_ reason: String?, translate t: TranslateFn) -> String {
        guard let reason, !reason.isEmpty, let key = matchReasonKeys[reason] else {
            return t("vaultDedupReasonGeneric", [:])
        }
        return t(key, [:])
    }

    private static let fieldLabelKeys: [String: String] = [
        "username": "vaultFieldUsername",
        "password": "vaultFieldPassword",
        "totpSecret": "vaultFieldTotp",
        "url": "vaultFieldUrl",
        "hosts": "vaultDiffFieldHosts",
        "note": "vaultFieldNote",
        "tags": "vaultDiffFieldTags",
        "recoveryCodes": "vaultFieldRecoveryCodes",
        "targetNodeId": "vaultFieldTargetNode",
        "allowedBots": "vaultDiffFieldAllowedBots",
        "autoApprove": "vaultAutoApprove",
        "privateKey": "vaultFieldPrivateKey",
        "passphrase": "vaultFieldPassphrase",
        "sshPublicKey": "vaultPublicKey",
        "sshHost": "vaultFieldSshHost",
        "sshPort": "vaultFieldSshPort",
        "passkeyPrivateKey": "vaultPrivateKey",
        "passkeyCredentialId": "vaultPasskeyCredId",
        "passkeyRpId": "vaultFieldPasskeyRpId",
        "passkeyAlgorithm": "vaultFieldPasskeyAlg",
    ]

    static func formatFieldLabel(_ field: String, translate t: TranslateFn) -> String {
        if field.hasPrefix("env:") {
            return t("vaultDiffFieldEnvKey", ["key": String(field.dropFirst(4))])
        }
        if field.hasPrefix("customFields:") {
            return t("vaultDiffFieldCustomKey", ["key": String(field.dropFirst("customFields:".count))])
        }
        if let key = fieldLabelKeys[field] {
            return t(key, [:])
        }
        return field
    }

    static func formatRefMigrationParts(_ refs: VaultRefMigrationSummary?, translate t: TranslateFn) -> [String] {
        guard let refs, refs.totalRefs > 0 else { return [] }
        var parts: [String] = []
        if let systemConfigs = refs.systemConfigs, !systemConfigs.isEmpty {
            var seen = Set<String>()
            var slotLabels: [String] = []
            for sc in systemConfigs {
                let lbl: String
                if let lk = sc.labelKey, !lk.isEmpty {
                    lbl = t(lk, [:])
                } else {
                    lbl = t("vaultRefMigrateSystemConfig", [:])
                }
                if seen.insert(lbl).inserted {
                    slotLabels.append(lbl)
                }
            }
            parts.append("\(t("vaultRefMigrateSystemConfig", [:])): \(slotLabels.joined(separator: ", "))")
        }
        if let bots = refs.bots, !bots.isEmpty {
            var seen = Set<String>()
            var names: [String] = []
            for b in bots {
                let name = (b.botName?.isEmpty == false ? b.botName! : b.botId)
                if seen.insert(name).inserted {
                    names.append(name)
                }
                if names.count >= 4 { break }
            }
            parts.append(t("vaultRefMigrateBots", ["n": bots.count, "names": names.joined(separator: ", ")]))
        }
        if let routines = refs.routines, !routines.isEmpty {
            parts.append(t("vaultRefMigrateRoutines", ["n": routines.count]))
        }
        if let harnesses = refs.customHarnesses, !harnesses.isEmpty {
            parts.append(t("vaultRefMigrateHarnesses", ["n": harnesses.count]))
        }
        if let trashed = refs.trashedBots, trashed > 0 {
            parts.append(t("vaultRefMigrateTrashedBots", ["n": trashed]))
        }
        if let pending = refs.pendingSecrets, pending > 0 {
            parts.append(t("vaultRefMigratePendingSecrets", ["n": pending]))
        }
        if let intra = refs.intraVaultRefs, intra > 0 {
            parts.append(t("vaultRefMigrateIntraVault", ["n": intra]))
        }
        return parts
    }

    static func mergeSuccessToast(_ res: VaultDedupMergeResponse, translate t: TranslateFn) -> String {
        let refs = res.refMigrations?.totalRefs ?? 0
        let key = res.sshConfigSynced == true ? "vaultDedupMergeSuccessSshToast" : "vaultDedupMergeSuccessToast"
        return t(key, ["groups": res.mergedGroups, "removed": res.eliminatedItems, "refs": refs])
    }
}
