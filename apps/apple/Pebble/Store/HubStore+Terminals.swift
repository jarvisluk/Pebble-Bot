import Foundation

extension HubStore {
    func refreshTerminalTargets() async {
        if let list = try? await api.listTerminalTargets() {
            terminalTargets = list
        }
    }

    func createTerminalSession(botId: String, taskId: String? = nil, target: String? = nil) async throws -> TerminalSession {
        let term = try await api.createTerminal(botId: botId, taskId: taskId, target: target)
        terminalsById[term.id] = term
        return term
    }

    func runScriptInTerminal(botId: String, command: String, taskId: String? = nil) async throws -> TerminalSession {
        let term = try await api.runTerminalCommand(botId: botId, command: command, taskId: taskId)
        terminalsById[term.id] = term
        return term
    }

    func listBotTerminals(botId: String) async throws -> [TerminalSession] {
        let list = try await api.listTerminals(botId: botId)
        for item in list {
            terminalsById[item.id] = item
        }
        return list
    }

    func handbackTerminalSession(termId: String, selection: String = "") async throws -> HandbackTerminalResponse {
        try await api.handbackTerminal(termId: termId, selection: selection)
    }

    func deleteTerminalSession(termId: String) {
        terminalsById.removeValue(forKey: termId)
        Task {
            try? await api.deleteTerminal(termId: termId)
        }
    }

    func terminalWSRequest(termId: String) throws -> URLRequest {
        try api.terminalWSRequest(termId: termId)
    }

    func showToast(_ message: String) {
        let clean = message.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !clean.isEmpty else { return }
        toastMessage = clean
        toastClearTask?.cancel()
        toastClearTask = Task { @MainActor [weak self] in
            try? await Task.sleep(nanoseconds: 2_600_000_000)
            guard !Task.isCancelled else { return }
            if self?.toastMessage == clean {
                self?.toastMessage = ""
            }
        }
    }
}
