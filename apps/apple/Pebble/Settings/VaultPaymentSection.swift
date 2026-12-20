import SwiftUI

func vaultPaymentMaskedSubtitle(_ item: VaultItemSummary) -> String {
    switch item.kind {
    case "payment_card":
        let brand = (item.cardBrand ?? "CARD").uppercased()
        let last4 = item.cardLast4 ?? "----"
        if let m = item.cardExpMonth, let y = item.cardExpYear, m > 0, y > 0 {
            return String(format: "%@ ••••%@ %02d/%02d", brand, last4, m, y % 100)
        }
        return "\(brand) ••••\(last4)"
    case "bank_account":
        return "\(item.bankName ?? "Bank") ••••\(item.accountLast4 ?? "----")"
    case "billing_address":
        return item.addrCitySummary ?? item.addrLabel ?? item.title
    default:
        return item.subtitle ?? ""
    }
}

struct VaultPaymentGrantsSectionView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    @State private var grants: [PaymentGrant] = []
    @State private var revokingID: String? = nil

    var body: some View {
        Section(hub.t("vaultSubGrants")) {
            if grants.isEmpty {
                Text(hub.t("vaultGrantsEmpty"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
            } else {
                ForEach(grants) { g in
                    let allow = g.merchantAllowlist ?? []
                    let anyMerchant = allow.isEmpty || allow.contains("*")
                    VStack(alignment: .leading, spacing: 4) {
                        HStack {
                            Text(formatVaultMinorAmount(g.maxAmountMinor, currency: g.currency))
                                .font(AppFont.font(.secondary, weight: .semibold, design: .monospaced))
                            Spacer()
                            Text("\(g.usedCount)/\(g.maxUses) · \(g.status)")
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                        }
                        if anyMerchant {
                            Text("⚠ \(hub.t("vaultGrantAnyMerchantWarning"))")
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(.orange)
                        } else {
                            Text(allow.joined(separator: ", "))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.text2)
                        }
                        if g.status == "active" {
                            HStack {
                                Text(g.expiresAt).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.mute)
                                Spacer()
                                Button(hub.t("vaultGrantRevoke"), role: .destructive) {
                                    revokingID = g.id
                                    Task {
                                        defer { revokingID = nil }
                                        if let updated = try? await hub.revokePaymentGrant(id: g.id),
                                           let idx = grants.firstIndex(where: { $0.id == updated.id }) {
                                            grants[idx] = updated
                                        }
                                    }
                                }
                                .disabled(revokingID == g.id)
                            }
                        }
                    }
                }
            }
        }
        .task {
            if let list = try? await hub.listPaymentGrants(includeInactive: true) {
                grants = list
            }
        }
    }
}

func copyVaultSecretWithAutoClear(_ value: String, clearAfterSeconds: Int = 30) {
    #if os(macOS)
    let pb = NSPasteboard.general
    pb.clearContents()
    pb.setString(value, forType: .string)
    DispatchQueue.main.asyncAfter(deadline: .now() + .seconds(clearAfterSeconds)) {
        if pb.string(forType: .string) == value { pb.clearContents() }
    }
    #else
    let pb = UIPasteboard.general
    pb.string = value
    DispatchQueue.main.asyncAfter(deadline: .now() + .seconds(clearAfterSeconds)) {
        if pb.string == value { pb.string = "" }
    }
    #endif
}
