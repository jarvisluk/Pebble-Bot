import SwiftUI

func buildInitialCardSettingValues(_ items: [ChatCardSetting]) -> [String: JSONValue] {
    var out: [String: JSONValue] = [:]
    for item in items {
        let slot = item.slotKey
        if let v = item.value {
            out[slot] = v
        } else {
            switch item.control ?? "text" {
            case "bool":
                out[slot] = .bool(false)
            case "harnesses", "projects":
                out[slot] = .array([])
            default:
                out[slot] = .string("")
            }
        }
    }
    return out
}

@MainActor
func formatAppliedCardSettingsSummary(_ items: [ChatCardSetting], hub: HubStore) -> String {
    guard !items.isEmpty else { return "" }
    func labelFor(_ item: ChatCardSetting) -> String {
        if let raw = item.label?.trimmingCharacters(in: .whitespacesAndNewlines), !raw.isEmpty {
            return raw
        }
        if let key = item.labelKey, !key.isEmpty {
            let loc = hub.t(key)
            if !loc.isEmpty && loc != key { return loc }
        }
        return item.key
    }
    func valueFor(_ item: ChatCardSetting) -> String {
        let v = item.applied ?? item.value
        let ctrl = item.control ?? "text"
        if ctrl == "bool" {
            return (v?.boolValue ?? false) ? hub.t("cardBoolOn") : hub.t("cardBoolOff")
        }
        if ctrl == "enum" {
            let s = (v?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if let ch = (item.choices ?? []).first(where: { $0.value == s }) {
                if let lk = ch.labelKey, !lk.isEmpty {
                    let loc = hub.t(lk)
                    if !loc.isEmpty && loc != lk { return loc }
                }
                if let lbl = ch.label, !lbl.isEmpty { return lbl }
            }
            return s
        }
        if ctrl == "harness" {
            let s = (v?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if s.isEmpty {
                return item.key == "desktop.harness" ? hub.t("deskWorkerFollowBot") : hub.t("cardSettingFollowDefault")
            }
            return harnessDisplayLabel(s, from: hub)
        }
        if ctrl == "int" {
            let s = (v?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if let u = item.unit, !u.isEmpty, !s.isEmpty { return "\(s)\(u)" }
            return s
        }
        if let list = v?.stringArrayValue {
            let clean = list.map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }
            return clean.isEmpty ? hub.t("botProjectTargetNone") : clean.joined(separator: ", ")
        }
        let s = (v?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if s.isEmpty { return hub.t("cardSettingFollowDefault") }
        let first = String(s.split(separator: "\n", maxSplits: 1).first ?? Substring(s))
        return first.count > 48 ? String(first.prefix(48)) + "…" : first
    }

    if items.count == 2 {
        let k0 = items[0].key
        let k1 = items[1].key
        if (k0 == "desktop.harness" && k1 == "desktop.model")
            || (k0 == "defaults.harness" && k1 == "defaults.model")
            || (k0 == "bot.harness" && k1 == "bot.model")
        {
            let h = ((items[0].applied ?? items[0].value)?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let m = ((items[1].applied ?? items[1].value)?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !h.isEmpty && !m.isEmpty { return "\(harnessDisplayLabel(h, from: hub)) / \(m)" }
            if !m.isEmpty { return m }
            if !h.isEmpty { return harnessDisplayLabel(h, from: hub) }
        }
    }
    return items.map { "\(labelFor($0)): \(valueFor($0))" }.joined(separator: " · ")
}

struct ActionCardSettingsView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var items: [ChatCardSetting]
    @Binding var values: [String: JSONValue]
    var disabled: Bool = false
    var inSidebar: Bool = false
    var accentColor: Color? = nil
    var onError: ((String) -> Void)? = nil
    var onEdited: (() -> Void)? = nil

    private var fieldSurface: Color { inSidebar ? p.float : p.s1 }

    private var allHarnesses: [HarnessInfo] { settingsHarnessList(from: hub) }

    private var installedHarnesses: [HarnessInfo] {
        let inst = installedHarnessList(from: hub)
        return inst.isEmpty ? allHarnesses : inst
    }

    private var needsDesktopTargets: Bool {
        items.contains { $0.control == "desktop_target" }
    }

    private var needsProjects: Bool {
        items.contains { $0.control == "project_target" || $0.control == "projects" }
    }

    private func labelFor(_ item: ChatCardSetting) -> String {
        if let raw = item.label?.trimmingCharacters(in: .whitespacesAndNewlines), !raw.isEmpty {
            return raw
        }
        if let key = item.labelKey, !key.isEmpty {
            let localized = hub.t(key)
            if !localized.isEmpty && localized != key {
                return localized
            }
        }
        return item.key
    }

    private func choiceLabel(_ ch: ChatCardChoice) -> String {
        if let key = ch.labelKey, !key.isEmpty {
            let localized = hub.t(key)
            if !localized.isEmpty && localized != key {
                return localized
            }
        }
        if let raw = ch.label?.trimmingCharacters(in: .whitespacesAndNewlines), !raw.isEmpty {
            return raw
        }
        return ch.value
    }

    private func stringBinding(for item: ChatCardSetting) -> Binding<String> {
        let slot = item.slotKey
        return Binding(
            get: { values[slot]?.stringValue ?? item.value?.stringValue ?? "" },
            set: { next in
                values[slot] = .string(next)
                onEdited?()
            }
        )
    }

    private func boolBinding(for item: ChatCardSetting) -> Binding<Bool> {
        let slot = item.slotKey
        return Binding(
            get: { values[slot]?.boolValue ?? item.value?.boolValue ?? false },
            set: { next in
                values[slot] = .bool(next)
                onEdited?()
            }
        )
    }

    private func listValue(for item: ChatCardSetting) -> [String] {
        let raw = values[item.slotKey]?.stringArrayValue ?? item.value?.stringArrayValue ?? []
        return raw.map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }
    }

    private func toggleListItem(_ id: String, for item: ChatCardSetting) {
        var cur = listValue(for: item)
        if let idx = cur.firstIndex(of: id) {
            cur.remove(at: idx)
        } else {
            cur.append(id)
        }
        values[item.slotKey] = .array(cur.map { .string($0) })
        onEdited?()
    }

    private func effectiveHarness(for item: ChatCardSetting) -> String {
        if let hKey = item.harnessKey, !hKey.isEmpty {
            let target = (item.target ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let sibSlot = target.isEmpty ? hKey : "\(target)::\(hKey)"
            if let s = values[sibSlot]?.stringValue ?? values[hKey]?.stringValue {
                return s.trimmingCharacters(in: .whitespacesAndNewlines)
            }
        }
        return (item.harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private func handleHarnessChanged(_ item: ChatCardSetting, next: String) {
        values[item.slotKey] = .string(next)
        onEdited?()
        if !next.isEmpty {
            Task { _ = try? await hub.loadModels(next, force: false) }
        }
        if item.key == "bot.harness" {
            let target = (item.target ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if let permItem = items.first(where: { $0.key == "bot.permissionMode" && ($0.target ?? "").trimmingCharacters(in: .whitespacesAndNewlines) == target }) {
                let curMode = values[permItem.slotKey]?.stringValue ?? permItem.value?.stringValue ?? ""
                let clamped = hub.clampPermissionMode(curMode, harnessId: next)
                if clamped != curMode {
                    values[permItem.slotKey] = .string(clamped)
                }
            }
            if let sbItem = items.first(where: { $0.key == "bot.workspaceSandbox" && ($0.target ?? "").trimmingCharacters(in: .whitespacesAndNewlines) == target }) {
                if !hub.supportsNativeSandbox(for: next) {
                    values[sbItem.slotKey] = .bool(false)
                }
            }
        }
    }

    private var compactHarnessOptions: [(id: String, label: String)] {
        let hasFlag = allHarnesses.contains { $0.supportsCompact != nil }
        var seen: Set<String> = []
        var out: [(id: String, label: String)] = []
        for h in allHarnesses {
            let norm = h.id.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            guard !norm.isEmpty else { continue }
            if hasFlag && h.supportsCompact != true { continue }
            if seen.insert(norm).inserted {
                out.append((norm, h.title))
            }
        }
        return out
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            ForEach(items) { item in
                settingRow(item)
            }
        }
        .padding(.top, 2)
        .disabled(disabled)
        .task(id: items.map(\.slotKey).joined(separator: ",")) {
            guard hub.isConnected else { return }
            if hub.settings == nil {
                _ = try? await hub.loadSettings()
            }
            if needsDesktopTargets && hub.desktopTargets.isEmpty {
                _ = try? await hub.refreshDesktopTargets()
            }
            if needsProjects && hub.projects.isEmpty {
                _ = try? await hub.refreshProjects(quiet: true)
            }
        }
    }

    @ViewBuilder
    private func settingRow(_ item: ChatCardSetting) -> some View {
        let label = labelFor(item)
        let control = item.control ?? "text"

        switch control {
        case "bool":
            let isSandbox = item.key == "bot.workspaceSandbox"
            let linkedH = isSandbox ? effectiveHarness(for: item) : ""
            let sandboxAllowed = !isSandbox || linkedH.isEmpty || hub.supportsNativeSandbox(for: linkedH)
            Toggle(isOn: Binding(
                get: { sandboxAllowed && (values[item.slotKey]?.boolValue ?? item.value?.boolValue ?? false) },
                set: { next in
                    values[item.slotKey] = .bool(next)
                    onEdited?()
                }
            )) {
                Text(label)
                    .font(AppFont.font(.secondary, weight: .medium))
                    .foregroundStyle(sandboxAllowed ? p.text : p.mute)
            }
            .toggleStyle(.switch)
            .controlSize(platformSwitchControlSize)
            .disabled(!sandboxAllowed)
            .frame(minHeight: platformIsTouch ? platformMinHitTarget : 28)

        case "harness":
            let emptyLabel = item.key == "desktop.harness"
                ? hub.t("deskWorkerFollowBot")
                : hub.t("cardSettingFollowDefault")
            let opts: [(String, String)] = (item.allowEmpty == true ? [("", emptyLabel)] : [])
                + installedHarnesses.map { ($0.id, $0.title) }
            let cur = stringBinding(for: item).wrappedValue
            VStack(alignment: .leading, spacing: 4) {
                rowHeader(label: label)
                menuSelect(
                    title: label,
                    selection: Binding(
                        get: { cur },
                        set: { handleHarnessChanged(item, next: $0) }
                    ),
                    options: opts,
                    fallbackLabel: cur.isEmpty ? emptyLabel : harnessLabelForSelection(cur, from: hub)
                )
            }

        case "model":
            let effHarness = effectiveHarness(for: item)
            let defHarness = hub.settings?.defaultHarness ?? installedHarnesses.first?.id ?? ""
            let placeholder = item.allowEmpty == false ? hub.t("model") : hub.t("rtModelPh")
            VStack(alignment: .leading, spacing: 4) {
                rowHeader(label: label)
                if effHarness.isEmpty {
                    GlobalModelFieldRow(
                        title: label,
                        defaultHarness: defHarness,
                        harnesses: installedHarnesses,
                        text: stringBinding(for: item),
                        placeholder: placeholder,
                        allowDefault: item.allowEmpty != false,
                        accentColor: accentColor,
                        onError: onError
                    )
                } else {
                    ModelFieldRow(
                        title: label,
                        harness: effHarness,
                        text: stringBinding(for: item),
                        placeholder: placeholder,
                        allowDefault: item.allowEmpty != false,
                        accentColor: accentColor,
                        onError: onError
                    )
                }
            }

        case "enum":
            let rawCur = stringBinding(for: item).wrappedValue
            let baseCur = (item.key == "bot.browserMode" && rawCur.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty) ? "auto" : rawCur
            let linkedH = item.key == "bot.permissionMode" ? effectiveHarness(for: item) : ""
            let filteredChoices: [ChatCardChoice] = {
                let all = item.choices ?? []
                guard item.key == "bot.permissionMode", !linkedH.isEmpty else { return all }
                let supported = hub.supportedPermissionModes(for: linkedH)
                return all.filter { supported.contains($0.value) }
            }()
            let cur = (item.key == "bot.permissionMode" && !linkedH.isEmpty)
                ? hub.clampPermissionMode(baseCur, harnessId: linkedH)
                : baseCur
            let locked = item.key == "bot.permissionMode" && !linkedH.isEmpty && filteredChoices.count <= 1
            let opts = filteredChoices.map { ($0.value, choiceLabel($0)) }
            VStack(alignment: .leading, spacing: 4) {
                rowHeader(label: label)
                menuSelect(
                    title: label,
                    selection: Binding(
                        get: { cur },
                        set: { next in
                            values[item.slotKey] = .string(next)
                            onEdited?()
                        }
                    ),
                    options: opts,
                    fallbackLabel: cur,
                    locked: locked
                )
            }

        case "desktop_target":
            let cur = stringBinding(for: item).wrappedValue
            let opts = desktopTargetOptions(botId: (item.target ?? "").trimmingCharacters(in: .whitespacesAndNewlines), current: cur)
            VStack(alignment: .leading, spacing: 4) {
                rowHeader(label: label)
                menuSelect(
                    title: label,
                    selection: stringBinding(for: item),
                    options: opts,
                    fallbackLabel: cur.isEmpty ? hub.t("deskBindDefault") : cur
                )
            }

        case "project_target":
            let opts = projectTargetOptions(current: stringBinding(for: item).wrappedValue)
            let cur = stringBinding(for: item).wrappedValue
            VStack(alignment: .leading, spacing: 4) {
                rowHeader(label: label)
                menuSelect(
                    title: label,
                    selection: stringBinding(for: item),
                    options: opts,
                    fallbackLabel: cur.isEmpty ? hub.t("botProjectTargetNone") : cur
                )
            }

        case "harnesses":
            let selected = listValue(for: item)
            let base = item.key.hasSuffix("autoCompactHarnesses")
                ? compactHarnessOptions
                : allHarnesses.map { ($0.id, $0.title) }
            let opts = mergedChipOptions(base: base, selected: selected)
            VStack(alignment: .leading, spacing: 4) {
                rowHeader(label: label)
                chipGroup(options: opts, selected: selected, item: item)
            }

        case "projects":
            let selected = listValue(for: item)
            let base = hub.projects.map { pItem in
                let nm = pItem.config.name?.trimmingCharacters(in: .whitespacesAndNewlines)
                return (pItem.id, (nm?.isEmpty == false ? nm! : pItem.id))
            }
            let opts = mergedChipOptions(base: base, selected: selected)
            VStack(alignment: .leading, spacing: 4) {
                rowHeader(label: label)
                chipGroup(options: opts, selected: selected, item: item)
            }

        case "int":
            VStack(alignment: .leading, spacing: 4) {
                rowHeader(label: label)
                HStack(spacing: 6) {
                    TextField(label, text: Binding(
                        get: { values[item.slotKey]?.stringValue ?? item.value?.stringValue ?? "" },
                        set: { raw in
                            let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
                            if let n = Int(trimmed) {
                                values[item.slotKey] = .number(Double(n))
                            } else {
                                values[item.slotKey] = .string(raw)
                            }
                            onEdited?()
                        }
                    ))
                    .textFieldStyle(.plain)
                    .font(AppFont.font(.secondary, design: .monospaced))
                    .foregroundStyle(p.text)
                    .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading)
                    .padding(.horizontal, 10)
                    .background(fieldSurface, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                    if let unit = item.unit, !unit.isEmpty {
                        Text(unit)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                    }
                }
            }

        case "textarea":
            VStack(alignment: .leading, spacing: 4) {
                rowHeader(label: label)
                TextField(label, text: stringBinding(for: item), axis: .vertical)
                    .textFieldStyle(.plain)
                    .font(AppFont.font(.secondary, design: .monospaced))
                    .foregroundStyle(p.text)
                    .lineLimit(3...6)
                    .padding(.horizontal, 10)
                    .padding(.vertical, 8)
                    .background(fieldSurface, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            }

        default:
            VStack(alignment: .leading, spacing: 4) {
                rowHeader(label: label)
                TextField(label, text: stringBinding(for: item))
                    .textFieldStyle(.plain)
                    .font(control == "time" ? AppFont.font(.secondary, design: .monospaced) : AppFont.font(.secondary))
                    .foregroundStyle(p.text)
                    .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading)
                    .padding(.horizontal, 10)
                    .background(fieldSurface, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            }
        }
    }

    private func rowHeader(label: String) -> some View {
        Text(label)
            .font(AppFont.font(.caption, weight: .medium))
            .foregroundStyle(p.text2)
            .fixedSize(horizontal: false, vertical: true)
            .padding(.horizontal, 2)
    }

    private func menuSelect(
        title: String,
        selection: Binding<String>,
        options: [(String, String)],
        fallbackLabel: String,
        locked: Bool = false
    ) -> some View {
        let currentLabel = options.first(where: { $0.0 == selection.wrappedValue })?.1 ?? fallbackLabel
        return HStack(spacing: 6) {
            Text(currentLabel)
                .font(AppFont.font(.secondary, weight: .medium))
                .foregroundStyle(locked ? p.mute : (selection.wrappedValue.isEmpty ? p.text2 : p.text))
                .lineLimit(1)
                .truncationMode(.tail)
            Spacer(minLength: 4)
            if !locked {
                Image(systemName: "chevron.up.chevron.down")
                    .font(AppFont.font(.caption, weight: .medium))
                    .foregroundStyle(p.text2)
                    .accessibilityHidden(true)
            }
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 4)
        .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading)
        .background(fieldSurface, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
        .accessibilityHidden(!locked)
        .overlay {
            if !locked {
                Menu {
                    ForEach(Array(options.enumerated()), id: \.offset) { _, opt in
                        Button {
                            selection.wrappedValue = opt.0
                        } label: {
                            if selection.wrappedValue == opt.0 {
                                Label(opt.1, systemImage: "checkmark")
                            } else {
                                Text(opt.1)
                            }
                        }
                    }
                } label: {
                    Color.clear
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                        .contentShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                }
                .hubBorderlessMenu()
                .menuIndicator(.hidden)
                .accessibilityLabel(title)
                .accessibilityValue(currentLabel)
                .help(title)
            }
        }
    }

    @ViewBuilder
    private func chipGroup(
        options: [(id: String, label: String)],
        selected: [String],
        item: ChatCardSetting
    ) -> some View {
        let accent = accentColor ?? p.accent
        FlowLayout(spacing: 6) {
            ForEach(options, id: \.id) { opt in
                let isOn = selected.contains(opt.id)
                if isOn {
                    Button {
                        toggleListItem(opt.id, for: item)
                    } label: {
                        HStack(spacing: 4) {
                            Image(systemName: "checkmark")
                                .font(AppFont.font(.caption, weight: .semibold))
                                .accessibilityHidden(true)
                            Text(opt.label)
                                .font(AppFont.font(.secondary, weight: .medium))
                        }
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(accent)
                    .hubProminentForeground(disabled: disabled)
                    .controlSize(platformControlSize)
                    .accessibilityAddTraits(.isSelected)
                } else {
                    Button {
                        toggleListItem(opt.id, for: item)
                    } label: {
                        Text(opt.label)
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.text2)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                }
            }
        }
    }

    private func desktopTargetOptions(botId: String, current: String) -> [(String, String)] {
        var seen: Set<String> = ["", "local"]
        let localLabel = hub.desktopTargets
            .first(where: { $0.id == "local" })
            .map { hub.desktopTargetDisplayName($0) }
            ?? hub.t("localDesktopName")
        var opts: [(String, String)] = [
            ("", hub.t("deskBindDefault")),
            ("local", localLabel),
        ]
        if let local = hub.desktopTargets.first(where: { $0.id == "local" }), local.virtualSupported == true, !botId.isEmpty {
            let vId = "virtual:\(botId)"
            seen.insert(vId)
            opts.append((vId, hub.t("deskBindLocalVirtual")))
        }
        for tr in hub.desktopTargets where tr.id != "local" {
            let nm = (tr.name?.isEmpty == false ? tr.name! : tr.id)
            if seen.insert(tr.id).inserted {
                opts.append((tr.id, nm))
            }
            if tr.virtual != true, tr.virtualSupported == true, !botId.isEmpty {
                let rvId = "\(tr.id):virtual:\(botId)"
                if seen.insert(rvId).inserted {
                    opts.append((rvId, hub.t("deskBindRemoteVirtual", ["name": nm])))
                }
            }
        }
        if !current.isEmpty && !seen.contains(current) {
            opts.append((current, current))
        }
        return opts
    }

    private func projectTargetOptions(current: String) -> [(String, String)] {
        var seen: Set<String> = [""]
        var opts: [(String, String)] = [("", hub.t("botProjectTargetNone"))]
        for proj in hub.projects {
            let pid = proj.id
            let pname = (proj.config.name?.trimmingCharacters(in: .whitespacesAndNewlines)).flatMap { $0.isEmpty ? nil : $0 } ?? pid
            if seen.insert(pid).inserted {
                opts.append((pid, pname))
            }
            for m in proj.mountList {
                let val = "\(pid)@\(m.nodeId)"
                if seen.insert(val).inserted {
                    let nodeLabel = (m.nodeName?.isEmpty == false ? m.nodeName! : m.nodeId)
                    opts.append((val, "\(pname) @ \(nodeLabel)"))
                }
            }
        }
        if !current.isEmpty && !seen.contains(current) {
            opts.append((current, current))
        }
        return opts
    }

    private func mergedChipOptions(base: [(id: String, label: String)], selected: [String]) -> [(id: String, label: String)] {
        var out = base
        var seen = Set(base.map(\.id))
        for id in selected where seen.insert(id).inserted {
            out.append((id, id))
        }
        return out
    }
}
