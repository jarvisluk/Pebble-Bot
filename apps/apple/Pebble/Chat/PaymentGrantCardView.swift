import SwiftUI

struct PaymentGrantCardView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    let card: ChatCard
    let action: ChatCardAction
    let dismissAction: ChatCardAction?
    var inSidebar: Bool = false

    @State private var bufferPct: Int = 0
    @State private var submitting: Bool = false
    @State private var localError: String = ""

    private var isGrantEnvelope: Bool { action.kind == "approve_payment_grant" }
    private var payload: [String: JSONValue] { action.payload ?? [:] }

    private func payloadString(_ key: String) -> String {
        if case .string(let s)? = payload[key] { return s }
        return ""
    }

    private func payloadInt64(_ key: String) -> Int64 {
        switch payload[key] {
        case .number(let n)?: return Int64(n)
        case .string(let s)?: return Int64(s) ?? 0
        default: return 0
        }
    }

    private var merchantAllowlist: [String] {
        guard case .array(let arr)? = payload["merchantAllowlist"] else { return [] }
        return arr.compactMap {
            if case .string(let s) = $0 { return s.trimmingCharacters(in: .whitespacesAndNewlines) }
            return nil
        }.filter { !$0.isEmpty }
    }

    private var baseAmountMinor: Int64 { payloadInt64("maxAmountMinor") }
    private var effectiveAmountMinor: Int64 {
        guard isGrantEnvelope, baseAmountMinor > 0 else { return baseAmountMinor }
        return Int64(ceil(Double(baseAmountMinor) * Double(100 + bufferPct) / 100.0))
    }

    private var currency: String {
        let c = payloadString("currency").uppercased()
        return c.isEmpty ? "USD" : c
    }

    private var isAnyMerchant: Bool {
        merchantAllowlist.isEmpty || merchantAllowlist.contains("*")
    }

    var body: some View {
        let brand = payloadString("cardBrand").uppercased()
        let last4 = payloadString("cardLast4")
        let cardDisplay = (!brand.isEmpty || !last4.isEmpty) ? "\(brand) ••••\(last4)" : payloadString("cardItemId")
        let maxUses = max(1, Int(payloadInt64("maxUses")))
        let expiresAt = payloadString("expiresAt")
        let billingLabel = payloadString("billingAddressLabel").isEmpty ? payloadString("billingAddressId") : payloadString("billingAddressLabel")

        VStack(alignment: .leading, spacing: 8) {
            Text(card.title).font(AppFont.font(.body, weight: .semibold)).foregroundStyle(p.text)

            VStack(spacing: 4) {
                row(hub.t("vaultGrantCardLabel"), cardDisplay, mono: true)
                row(hub.t("vaultGrantCapLabel"), formatVaultMinorAmount(effectiveAmountMinor, currency: currency), mono: true)
                HStack(alignment: .firstTextBaseline) {
                    Text(hub.t("vaultGrantMerchantsLabel")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                    Spacer()
                    if isAnyMerchant {
                        Text("⚠ \(hub.t("vaultGrantAnyMerchantWarning"))")
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(.orange)
                    } else {
                        Text(merchantAllowlist.joined(separator: ", "))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.text2)
                            .multilineTextAlignment(.trailing)
                    }
                }
                row(hub.t("vaultGrantMaxUsesLabel"), "\(maxUses)", mono: true)
                if !expiresAt.isEmpty {
                    row(hub.t("vaultGrantTtlLabel"), expiresAt, mono: true)
                }
                if !billingLabel.isEmpty {
                    row(hub.t("vaultGrantBillingLabel"), billingLabel, mono: false)
                }
            }
            .padding(.vertical, 6)

            if isGrantEnvelope && baseAmountMinor > 0 {
                HStack(spacing: 6) {
                    ForEach([0, 10, 20], id: \.self) { pct in
                        let label = pct == 0 ? hub.t("vaultGrantBufferExact") : (pct == 10 ? hub.t("vaultGrantBuffer10") : hub.t("vaultGrantBuffer20"))
                        Button(label) { bufferPct = pct }
                            .buttonStyle(.bordered)
                            .tint(bufferPct == pct ? p.text : p.mute)
                            .controlSize(platformControlSize)
                            .disabled(submitting)
                    }
                }
            }

            if !localError.isEmpty {
                Text(localError).font(AppFont.font(.caption)).foregroundStyle(p.pinkInk)
            }

            HStack(spacing: 8) {
                Spacer()
                Button(hub.t("vaultGrantDecline")) {
                    respond(approve: false)
                }
                .buttonStyle(.borderless)
                .foregroundStyle(p.text2)
                .disabled(submitting)

                Button(submitting ? hub.t("cardSubmitting") : hub.t("vaultGrantApprove")) {
                    respond(approve: true)
                }
                .buttonStyle(.borderedProminent)
                .tint(p.accent)
                .hubProminentForeground(disabled: submitting, activeForeground: p.text)
                .controlSize(platformControlSize)
                .disabled(submitting)
            }
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 12)
        .frame(maxWidth: inSidebar ? .infinity : 420, alignment: .leading)
        .background(p.card, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
    }

    @ViewBuilder private func row(_ label: String, _ value: String, mono: Bool) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            Text(label).font(AppFont.font(.caption)).foregroundStyle(p.mute)
            Spacer(minLength: 8)
            Text(value)
                .font(mono ? AppFont.font(.caption, design: .monospaced) : AppFont.font(.caption))
                .foregroundStyle(mono ? p.text : p.text2)
                .multilineTextAlignment(.trailing)
        }
    }

    private func respond(approve: Bool) {
        guard !submitting else { return }
        localError = ""
        submitting = true
        let actionID = approve ? action.id : (dismissAction?.id ?? "dismiss")
        let values: [String: JSONValue]? = (approve && isGrantEnvelope) ? ["maxAmountMinor": .number(Double(effectiveAmountMinor))] : nil
        Task {
            defer { submitting = false }
            do {
                try await hub.respondPaymentRequest(cardId: card.id, actionId: actionID, values: values)
            } catch {
                localError = error.localizedDescription
            }
        }
    }
}

func formatVaultMinorAmount(_ amountMinor: Int64, currency: String) -> String {
    let code = currency.uppercased()
    let zeroDec: Set<String> = ["BIF", "CLP", "DJF", "GNF", "ISK", "JPY", "KMF", "KRW", "PYG", "RWF", "UGX", "UYI", "VND", "VUV", "XAF", "XOF", "XPF"]
    let threeDec: Set<String> = ["BHD", "IQD", "JOD", "KWD", "LYD", "OMR", "TND"]
    let exp = zeroDec.contains(code) ? 0 : (threeDec.contains(code) ? 3 : 2)
    let val = Double(amountMinor) / pow(10.0, Double(exp))
    return String(format: "%@ %.\(exp)f", code, val)
}
