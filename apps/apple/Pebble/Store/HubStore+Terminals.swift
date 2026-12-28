import Foundation
extension HubStore {
    func refreshTerminalTargets() async {
        if let list = try? await api.listTerminalTargets() { terminalTargets = list }
    }
    func createTerminalSession(botId: String, taskId: String? = nil, target: String? = nil) async throws -> TerminalSession { let term = try await api.createTerminal(botId: botId, taskId: taskId, target: target); terminalsById[term.id] = term; return term }; func runScriptInTerminal(botId: String, command: String, taskId: String? = nil, target: String? = nil) async throws -> TerminalSession { let term = try await api.runTerminalCommand(botId: botId, command: command, taskId: taskId, target: target); terminalsById[term.id] = term; return term }
    func listBotTerminals(botId: String) async throws -> [TerminalSession] {
        let list = try await api.listTerminals(botId: botId); for item in list { terminalsById[item.id] = item }; return list
    }
    func handbackTerminalSession(termId: String, selection: String = "") async throws -> HandbackTerminalResponse { try await api.handbackTerminal(termId: termId, selection: selection) }
    func deleteTerminalSession(termId: String) {
        terminalsById.removeValue(forKey: termId); Task { try? await api.deleteTerminal(termId: termId) }
    }
    func terminalWSRequest(termId: String) throws -> URLRequest { try api.terminalWSRequest(termId: termId) }
    func clearToast() {
        toastClearTask?.cancel()
        toastClearTask = nil
        toastMessage = ""
        toastActionLabel = ""
        toastAction = nil
    }
    func showToast(_ message: String, actionLabel: String? = nil, action: (() -> Void)? = nil) {
        let clean = message.trimmingCharacters(in: .whitespacesAndNewlines); guard !clean.isEmpty else { return }
        let cleanAction = (actionLabel ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        toastMessage = clean
        toastActionLabel = action != nil ? cleanAction : ""
        toastAction = action
        toastClearTask?.cancel()
        let durationNs: UInt64 = (action != nil && !cleanAction.isEmpty) ? 4_500_000_000 : 2_600_000_000
        toastClearTask = Task { @MainActor [weak self] in
            try? await Task.sleep(nanoseconds: durationNs); guard !Task.isCancelled else { return }
            if self?.toastMessage == clean {
                self?.toastMessage = ""
                self?.toastActionLabel = ""
                self?.toastAction = nil
            }
        }
    }
}
