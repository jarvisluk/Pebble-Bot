import SwiftUI

struct RoutinesSection: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    var botId: String
    var onSelectTask: ((String, String?) -> Void)? = nil

    @State private var editing: RoutineItem?
    @State private var historyTarget: RoutineItem?
    @State private var creating = false
    @State private var err = ""
    @State private var confirm: ConfirmItem?
    @State private var copyFeedbackSeq = 0

    private var list: [RoutineItem] { hub.routines[botId] ?? [] }
    private var hasAnyActiveError: Bool { list.contains(where: { $0.enabled != false && $0.isErrorActive }) }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 8) {
                Text(hub.t("routines"))
                Spacer()
                if hasAnyActiveError {
                    Button(hub.t("rtAckAllErrors")) {
                        err = ""
                        Task {
                            do { try await hub.ackAllRoutineErrors(botId) }
                            catch { err = errText(error, hub.t("opFailed")) }
                        }
                    }
                    .buttonStyle(.borderless)
                    .font(AppFont.font(.caption, weight: .medium))
                    .foregroundStyle(p.accent)
                }
                Button { creating = true } label: {
                    Label(hub.t("addShort"), systemImage: "plus")
                        .labelStyle(.iconOnly)
                        .hubTouchTarget()
                }
                .buttonStyle(.borderless)
                .accessibilityLabel(hub.t("addShort"))
                .help(hub.t("addShort"))
            }
            .font(AppFont.font(.secondary))
            .foregroundStyle(p.mute)
            .padding(.horizontal, 16)

            VStack(alignment: .leading, spacing: 0) {
                if !err.isEmpty {
                    StatusText(text: err)
                        .padding(.horizontal, 16)
                        .padding(.vertical, 12)
                }
                if list.isEmpty {
                    Text(hub.t("rtEmpty"))
                        .foregroundStyle(.secondary)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.horizontal, 16)
                        .padding(.vertical, 12)
                } else {
                    ForEach(Array(list.enumerated()), id: \.element.id) { idx, rt in
                        if idx > 0 {
                            Rectangle()
                                .fill(Color.primary.opacity(p.dark ? 0.10 : 0.08))
                                .frame(height: 0.5)
                                .padding(.leading, 16)
                        }
                        row(rt)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(.horizontal, 16)
                            .padding(.vertical, 12)
                    }
                }
            }
            .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
            .background(p.formCard, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
        }
        .sensoryFeedback(.success, trigger: copyFeedbackSeq)
        .confirmAlert($confirm)
        .sheet(isPresented: $creating) {
            RoutineEditor(botId: botId, routine: nil)
                .hubSheetFrame(width: 520, height: 640)
        }
        .sheet(item: $editing) { rt in
            RoutineEditor(botId: botId, routine: rt)
                .hubSheetFrame(width: 520, height: 640)
        }
        .sheet(item: $historyTarget) { rt in
            RoutineRunsSheet(
                botId: botId,
                routine: rt,
                onSelectTask: onSelectTask
            )
            .hubSheetFrame(width: 560, height: 620)
        }
    }

    private func statusText(_ s: String?) -> String {
        switch s {
        case "ok": return hub.t("rtStatusOk")
        case "silent": return hub.t("rtStatusSilent")
        case "error": return hub.t("rtStatusError")
        default: return ""
        }
    }

    private func row(_ rt: RoutineItem) -> some View {
        let dailyAt = (rt.dailyAt ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let cronExpr = (rt.cron ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let runAt = (rt.runAt ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let hasWatch = !(rt.watchCommand ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        let trig = [
            (rt.everyMinutes ?? 0) > 0 ? hub.t("rtEveryShort", ["n": rt.everyMinutes!]) : "",
            dailyAt.isEmpty ? "" : hub.t("rtDailyShort", ["time": dailyAt]),
            cronExpr.isEmpty ? "" : "Cron \(cronExpr)",
            runAt.isEmpty ? "" : hub.t("rtRunAtShort", ["time": runAt]),
            rt.webhookTrigger == true ? hub.t("rtWebhookTag") : "",
        ].filter { !$0.isEmpty }.joined(separator: " · ")
        let running = rt.running ?? false

        let nextStamp = (rt.enabled ?? false) ? formatShortTime(rt.nextRunAt) : ""
        let lastRunStamp = nextStamp.isEmpty ? formatShortTime(rt.lastRun?.finishedAt ?? rt.lastRun?.startedAt) : ""
        let timingText = !nextStamp.isEmpty
            ? hub.t("rtNextAt", ["time": nextStamp])
            : (!lastRunStamp.isEmpty ? hub.t("rtLastRun", ["time": lastRunStamp]) : "")
        let meta = [trig, timingText].filter { !$0.isEmpty }.joined(separator: " · ")

        let watchExit = rt.watchState?.lastExitCode ?? 0
        let watchFailText = (hasWatch && watchExit != 0)
            ? "\(hub.t("rtWatchTag")) · \(hub.t("rtWatchFailed", ["code": watchExit]))"
            : ""
        let rawErr = (rt.lastRun?.error ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let lastErr = rawErr.isEmpty ? watchFailText : rawErr

        let isActiveErr = !running && rt.isErrorActive
        let isAckedErr = !running && rt.isErrorAcked
        let statusDisplay: (text: String, color: Color, showDot: Bool)? = {
            if running { return (hub.t("rtStatusRunning"), p.sageInk, true) }
            if isActiveErr { return (hub.t("rtStatusError"), p.danger, true) }
            if isAckedErr { return (hub.t("rtErrorAcked"), p.mute, false) }
            if rt.enabled != true { return (hub.t("rtDisabled"), p.mute, false) }
            if rt.lastRun?.status == "ok" { return (hub.t("rtStatusOk"), p.sageInk, true) }
            if rt.lastRun?.status == "silent" { return (hub.t("rtStatusSilent"), p.mute, false) }
            return nil
        }()
        let latestTaskId = onSelectTask != nil ? rt.latestTaskId : nil

        return VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 6) {
                Text(rt.name ?? rt.id).font(AppFont.font(.body, weight: .semibold)).lineLimit(1)
                Spacer()
                Toggle(rt.name ?? rt.id, isOn: Binding(get: { rt.enabled ?? false }, set: { v in
                    Task { do { try await hub.updateRoutine(botId, rt.id, ["enabled": v]) } catch { err = errText(error, hub.t("rtStatusUpdateFailed")) } }
                }))
                .labelsHidden()
                .toggleStyle(.switch)
                .controlSize(platformSwitchControlSize)
                .tint(p.sageInk)
                .accessibilityLabel(rt.name ?? rt.id)
            }
            if statusDisplay != nil || !meta.isEmpty {
                HStack(spacing: 5) {
                    if let st = statusDisplay {
                        StatusIndicator(text: st.text, color: st.color, showDot: st.showDot)
                    }
                    if statusDisplay != nil && !meta.isEmpty {
                        Text("·")
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                    }
                    if !meta.isEmpty {
                        Text(meta)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                }
            }
            if !lastErr.isEmpty {
                if let tid = latestTaskId {
                    Button {
                        onSelectTask?(tid, rt.name ?? rt.id)
                    } label: {
                        HStack(alignment: .top, spacing: 4) {
                            Text(lastErr)
                                .font(AppFont.font(.caption))
                                .foregroundStyle(isActiveErr ? p.danger : p.mute)
                                .lineLimit(2)
                                .multilineTextAlignment(.leading)
                            Spacer(minLength: 4)
                            Image(systemName: "chevron.right")
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(isActiveErr ? p.danger : p.mute)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .buttonStyle(.plain)
                    .accessibilityHint(hub.t("rtViewLatestRun"))
                } else {
                    Text(lastErr)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(isActiveErr ? p.danger : p.mute)
                        .lineLimit(2)
                }
            }
            FlowLayout(spacing: 8) {
                Button(running ? hub.t("rtRunningBtn") : hub.t("rtRunNow")) {
                    err = ""
                    Task { do { try await hub.runRoutine(botId, rt.id) } catch { err = errText(error, hub.t("rtRunFailed")) } }
                }
                .disabled(running)
                if let tid = latestTaskId {
                    Button(hub.t("rtViewLatestRun")) {
                        onSelectTask?(tid, rt.name ?? rt.id)
                    }
                }
                Button(hub.t("rtRunsBtn")) {
                    historyTarget = rt
                }
                if isActiveErr {
                    Button(hub.t("rtAckError")) {
                        err = ""
                        Task {
                            do { try await hub.ackRoutineError(botId, rt.id) }
                            catch { err = errText(error, hub.t("opFailed")) }
                        }
                    }
                }
                Menu {
                    Button(hub.t("edit"), systemImage: "pencil") { editing = rt }
                    if isAckedErr {
                        Button(hub.t("rtUnackError"), systemImage: "bell.badge") {
                            err = ""
                            Task {
                                do { try await hub.ackRoutineError(botId, rt.id, clear: true) }
                                catch { err = errText(error, hub.t("opFailed")) }
                            }
                        }
                    }
                    if rt.webhookTrigger == true, let path = rt.webhookPath, !path.isEmpty {
                        Button(hub.t("rtCopyWebhook"), systemImage: "doc.on.doc") {
                            var base = hub.baseURL
                            if base.hasSuffix("/") { base.removeLast() }
                            copyToClipboard(base + path)
                            copyFeedbackSeq += 1
                        }
                    }
                    Divider()
                    Button(hub.t("delete"), systemImage: "trash", role: .destructive) {
                        confirm = ConfirmItem(title: hub.t("rtDeleteTitle", ["name": rt.name ?? rt.id]), message: hub.t("rtDeleteDesc")) {
                            try? await hub.deleteRoutine(botId, rt.id)
                        }
                    }
                } label: {
                    Label(hub.t("moreActions"), systemImage: "ellipsis.circle").labelStyle(.iconOnly)
                }
                .menuIndicator(.hidden)
                .accessibilityLabel(hub.t("moreActions"))
                .help(hub.t("moreActions"))
                .fixedSize()
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
        }
        .padding(.vertical, 4)
    }
}

struct RoutineRunsSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.dismiss) private var dismiss

    var botId: String
    var routine: RoutineItem
    var onSelectTask: ((String, String?) -> Void)?

    @State private var runs: [RoutineRun] = []
    @State private var loading = false
    @State private var err = ""

    private var latestRoutine: RoutineItem {
        hub.routines[botId]?.first(where: { $0.id == routine.id }) ?? routine
    }

    var body: some View {
        HubSheetScaffold(
            title: "\(latestRoutine.name ?? latestRoutine.id) · \(hub.t("rtRunsTitle"))",
            onClose: { dismiss() }
        ) {
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    if let ws = latestRoutine.watchState,
                       !(ws.lastCheckedAt ?? "").isEmpty {
                        let checked = formatStamp(ws.lastCheckedAt)
                        let exitCode = ws.lastExitCode ?? 0
                        HStack(spacing: 8) {
                            Text(hub.t("rtLastChecked", ["time": checked]))
                                .font(AppFont.font(.caption, weight: .medium))
                                .foregroundStyle(p.text2)
                            Spacer(minLength: 6)
                            Tag(
                                text: exitCode == 0 ? hub.t("rtWatchNoChange") : hub.t("rtWatchFailed", ["code": exitCode]),
                                bg: exitCode == 0 ? p.sage : p.pink,
                                fg: exitCode == 0 ? p.sageInk : p.pinkInk
                            )
                        }
                        .padding(.horizontal, 14)
                        .padding(.vertical, 10)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(p.card, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                    }

                    if !err.isEmpty {
                        StatusText(text: err)
                    }

                    if loading && runs.isEmpty {
                        ProgressView()
                            .frame(maxWidth: .infinity, alignment: .center)
                            .padding(.vertical, 24)
                    } else if runs.isEmpty {
                        ContentUnavailableView(hub.t("rtRunsEmpty"), systemImage: "clock")
                            .frame(maxWidth: .infinity)
                            .padding(16)
                            .background(p.card, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
                    } else {
                        ForEach(runs) { run in
                            runCard(run)
                        }
                    }
                }
                .padding(16)
            }
            .background(p.page.ignoresSafeArea())
        }
        .task(id: "\(botId)-\(routine.id)") {
            await reload()
        }
    }

    private func triggerLabel(_ t: String?) -> String {
        switch (t ?? "").lowercased() {
        case "manual": return hub.t("rtTriggerManual")
        case "webhook": return hub.t("rtTriggerWebhook")
        default: return hub.t("rtTriggerSchedule")
        }
    }

    private func statusBadge(_ s: String?) -> (text: String, bg: Color, fg: Color) {
        switch s {
        case "ok": return (hub.t("rtStatusOk"), p.sage, p.sageInk)
        case "silent": return (hub.t("rtStatusSilent"), p.s1, p.text2)
        case "error": return (hub.t("rtStatusError"), p.pink, p.pinkInk)
        default: return (s ?? "", p.s1, p.text2)
        }
    }

    private func runCard(_ run: RoutineRun) -> some View {
        let badge = statusBadge(run.status)
        let stamp = formatStamp(run.startedAt ?? run.finishedAt)
        let dur = formatDurationMs(run.durationMs)
        let cost = (run.costUsd ?? 0) > 0 ? String(format: "$%.4f", run.costUsd!) : ""
        let meta = [triggerLabel(run.trigger), harnessDisplayLabel(run.harness, from: hub), run.model ?? "", dur, cost, stamp]
            .filter { !$0.isEmpty }
            .joined(separator: " · ")
        let outText = (run.output ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let errText = (run.error ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let canOpenTask = onSelectTask != nil && run.id.hasPrefix("tsk_")

        return VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                if !badge.text.isEmpty {
                    Tag(text: badge.text, bg: badge.bg, fg: badge.fg)
                }
                Spacer(minLength: 4)
                if canOpenTask {
                    Button(hub.t("rtOpenTask")) {
                        dismiss()
                        onSelectTask?(run.id, latestRoutine.name ?? latestRoutine.id)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                }
            }
            if !meta.isEmpty {
                Text(meta)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(.secondary)
                    .lineLimit(2)
            }
            if !errText.isEmpty {
                Text(errText)
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.danger)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            if !outText.isEmpty {
                Text(outText)
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(p.card, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
    }

    private func reload() async {
        loading = true
        defer { loading = false }
        do {
            runs = try await hub.fetchRoutineRuns(botId, routine.id, limit: 20)
            err = ""
        } catch {
            err = errText(error, hub.t("connFailed"))
        }
    }
}
