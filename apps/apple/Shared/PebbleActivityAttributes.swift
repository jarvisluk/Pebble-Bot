import Foundation
#if os(iOS)
import ActivityKit
import AppIntents
#endif

struct PebbleActivityAttributes: Codable {
    struct SubBotItem: Codable, Hashable {
        var taskId: String
        var label: String
        var avatar: String?
        var color: String?
        var phase: String
        var statusText: String

        init(taskId: String, label: String, avatar: String? = nil, color: String? = nil, phase: String, statusText: String) {
            self.taskId = taskId
            self.label = label
            self.avatar = avatar
            self.color = color
            self.phase = phase
            self.statusText = statusText
        }
    }

    struct BotItem: Codable, Hashable {
        var botId: String
        var botName: String
        var botAvatar: String?
        var botColor: String?
        var phase: String
        var statusText: String
        var startedAt: Double
        var summary: String?
        var recentTools: [String]?
        var activeSubBotCount: Int?
        var blockedSubBotCount: Int?

        init(
            botId: String,
            botName: String,
            botAvatar: String? = nil,
            botColor: String? = nil,
            phase: String,
            statusText: String,
            startedAt: Double,
            summary: String? = nil,
            recentTools: [String]? = nil,
            activeSubBotCount: Int? = nil,
            blockedSubBotCount: Int? = nil
        ) {
            self.botId = botId
            self.botName = botName
            self.botAvatar = botAvatar
            self.botColor = botColor
            self.phase = phase
            self.statusText = statusText
            self.startedAt = startedAt
            self.summary = summary
            self.recentTools = recentTools
            self.activeSubBotCount = activeSubBotCount
            self.blockedSubBotCount = blockedSubBotCount
        }
    }

    struct ContentState: Codable, Hashable {
        var phase: String
        var statusText: String
        var stepCount: Int
        var startedAt: Double
        var summary: String?
        var takeoverReason: String?
        var takeoverTarget: String?
        var takeoverCount: Int?
        var activeTaskCount: Int?
        var queuedCount: Int?
        var recentTools: [String]?
        var botId: String?
        var botName: String?
        var botAvatar: String?
        var botColor: String?
        var targetName: String?
        var bots: [BotItem]?
        var totalActiveBots: Int?
        var subBots: [SubBotItem]?
        var overflowSubBotCount: Int?
        var blockedSubBotCount: Int?

        init(
            phase: String,
            statusText: String,
            stepCount: Int,
            startedAt: Double,
            summary: String? = nil,
            takeoverReason: String? = nil,
            takeoverTarget: String? = nil,
            takeoverCount: Int? = nil,
            activeTaskCount: Int? = nil,
            queuedCount: Int? = nil,
            recentTools: [String]? = nil,
            botId: String? = nil,
            botName: String? = nil,
            botAvatar: String? = nil,
            botColor: String? = nil,
            targetName: String? = nil,
            bots: [BotItem]? = nil,
            totalActiveBots: Int? = nil,
            subBots: [SubBotItem]? = nil,
            overflowSubBotCount: Int? = nil,
            blockedSubBotCount: Int? = nil
        ) {
            self.phase = phase
            self.statusText = statusText
            self.stepCount = stepCount
            self.startedAt = startedAt
            self.summary = summary
            self.takeoverReason = takeoverReason
            self.takeoverTarget = takeoverTarget
            self.takeoverCount = takeoverCount
            self.activeTaskCount = activeTaskCount
            self.queuedCount = queuedCount
            self.recentTools = recentTools
            self.botId = botId
            self.botName = botName
            self.botAvatar = botAvatar
            self.botColor = botColor
            self.targetName = targetName
            self.bots = bots
            self.totalActiveBots = totalActiveBots
            self.subBots = subBots
            self.overflowSubBotCount = overflowSubBotCount
            self.blockedSubBotCount = blockedSubBotCount
        }

        var startedDate: Date {
            Date(timeIntervalSince1970: startedAt > 0 ? startedAt : 1_700_000_000)
        }
    }

    var kind: String
    var botId: String?
    var botName: String?
    var botAvatar: String?
    var botColor: String?
    var target: String?
    var targetName: String?

    init(kind: String, botId: String? = nil, botName: String? = nil, botAvatar: String? = nil, botColor: String? = nil, target: String? = nil, targetName: String? = nil) {
        self.kind = kind
        self.botId = botId
        self.botName = botName
        self.botAvatar = botAvatar
        self.botColor = botColor
        self.target = target
        self.targetName = targetName
    }
}

#if os(iOS)
extension PebbleActivityAttributes: ActivityAttributes {}
#endif

enum PebbleLiveActivityToolKind: String, Codable, Equatable, CaseIterable, Sendable {
    case thinking
    case searching
    case reading
    case editing
    case terminal
    case browsing
    case subBots
    case extensionTool
    case desktop

    var sfSymbolName: String {
        switch self {
        case .thinking: return "sparkles"
        case .searching: return "magnifyingglass"
        case .reading: return "doc.text"
        case .editing: return "pencil.line"
        case .terminal: return "terminal"
        case .browsing: return "globe"
        case .subBots: return "square.stack.3d.up"
        case .extensionTool: return "puzzlepiece.extension"
        case .desktop: return "display"
        }
    }

    var l10nKey: String {
        switch self {
        case .thinking: return "la.tool.thinking"
        case .searching: return "la.tool.searching"
        case .reading: return "la.tool.reading"
        case .editing: return "la.tool.editing"
        case .terminal: return "la.tool.terminal"
        case .browsing: return "la.tool.browsing"
        case .subBots: return "la.tool.subbots"
        case .extensionTool: return "la.tool.extension"
        case .desktop: return "la.tool.desktop"
        }
    }

    private static let allLocalizedStrings: [[String: String]] = {
        let codes = ["zh-Hans", "zh-Hant", "ja", "ko", "ru", "es", "fr", "de"]
        var maps: [[String: String]] = []
        for code in codes {
            let candidates: [String?] = [
                Bundle.main.path(forResource: code, ofType: "lproj").map { ($0 as NSString).appendingPathComponent("Localizable.strings") },
                "apps/apple/PebbleLiveActivity/\(code).lproj/Localizable.strings"
            ]
            for case let path? in candidates where FileManager.default.fileExists(atPath: path) {
                if let dict = NSDictionary(contentsOfFile: path) as? [String: String] {
                    maps.append(dict)
                    break
                }
            }
        }
        return maps
    }()

    private static let zhStrings: [String: String] = allLocalizedStrings.first ?? [:]

    private static let thinkingExact: Set<String> = {
        var set: Set<String> = [
            "thinking…", "thinking...", "thinking",
            "queued",
            "automation resumed",
            "takeover resolved", "takeover completed"
        ]
        for dict in allLocalizedStrings {
            for key in ["la.status.thinking", "la.status.queued", "la.status.resumed", "la.status.takeoverDone"] {
                if let val = dict[key]?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(), !val.isEmpty {
                    set.insert(val)
                    let stripped = val.trimmingCharacters(in: CharacterSet(charactersIn: ".…"))
                    if !stripped.isEmpty {
                        set.insert(stripped)
                        set.insert(stripped + "...")
                    }
                }
            }
        }
        return set
    }()

    private static let browsingTokens: Set<String> = [
        "web_search", "websearch", "web_fetch", "webfetch",
        "google_search", "google:search", "google:browse",
        "brave_search", "exa_search", "tavily", "tavily_search",
        "browser", "agent-browser", "agent_browser", "web_browser",
        "web_browser_agent:actuate", "actuate", "playwright", "puppeteer",
        "navigate", "open_url", "fetch_url", "browse", "curl", "wget", "http_request"
    ]

    private static let subBotTokens: Set<String> = [
        "task", "subagent", "sub_agent", "invoke_subagent", "spawn_agent",
        "spawn_subagent", "delegate", "agent_task", "dispatch_agent",
        "wait_task", "wait_for_task", "send_message"
    ]

    private static let searchingTokens: Set<String> = [
        "rg", "ripgrep", "grep", "egrep", "fgrep", "ugrep", "ack", "ag",
        "glob", "find", "fd", "batch_search", "file_search", "code_search",
        "search_files", "search_code", "find_by_name", "grep_search",
        "symbol_search", "quick_outline", "memory_search", "workspace_search", "search"
    ]

    private static let readingTokens: Set<String> = [
        "read", "read_file", "read_slices", "read_many_files", "read_resource",
        "view", "view_file", "view_code_item", "view_line_range",
        "cat", "head", "tail", "less", "more", "ls", "dir",
        "list_dir", "list_directory", "list_files", "tree", "stat", "file",
        "inspect", "open_file", "get_file", "load_file", "memory_view", "memory_list"
    ]

    private static let editingTokens: Set<String> = [
        "edit", "edit_file", "multi_edit", "multiedit", "fast_edit_file",
        "apply_edits", "apply_patch", "patch", "write", "write_file",
        "write_to_file", "create_file", "notebookedit", "notebook_edit",
        "replace", "str_replace", "str_replace_editor", "str_replace_based_edit_tool",
        "insert_edit_into_file", "delete_file", "remove_file",
        "sed", "gofmt", "prettier", "eslint", "memory_save", "memory_delete"
    ]

    private static let terminalTokens: Set<String> = [
        "bash", "sh", "zsh", "fish", "pwsh", "powershell", "cmd", "shell", "terminal",
        "exec", "exec_command", "execute", "execute_bash", "run_command",
        "run_terminal_cmd", "run_in_terminal", "run_checks", "command_status",
        "send_command_input", "manage_task", "poll_execution", "cancel_execution",
        "go", "git", "gh", "make", "cmake", "ninja", "cargo", "rustc",
        "npm", "npx", "pnpm", "yarn", "bun", "node", "deno",
        "python", "python3", "uv", "pip", "pytest",
        "swift", "swiftc", "xcodebuild", "xcrun", "gradle", "gradlew", "mvn",
        "javac", "java", "kotlinc", "adb", "docker", "kubectl", "helm", "terraform",
        "ssh", "scp", "rsync", "tar", "zip", "unzip", "chmod", "mkdir", "cp", "mv", "rm",
        "kill", "pkill", "ps", "pgrep", "lsof"
    ]

    private static let explicitExtensionTokens: Set<String> = [
        "lookup_skills", "get_skill_resources", "expand_tools", "retriever:expand_tools",
        "save_skill", "update_skill", "pebble_mcp"
    ]

    static func resolve(
        isDesktop: Bool = false,
        isMultiBot: Bool = false,
        statusText: String,
        activeSubBotCount: Int = 0
    ) -> PebbleLiveActivityToolKind {
        if isDesktop { return .desktop }
        if isMultiBot { return .subBots }

        let trimmed = statusText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            return activeSubBotCount > 0 ? .subBots : .thinking
        }
        let lower = trimmed.lowercased()

        if thinkingExact.contains(lower) {
            return .thinking
        }
        let zhRunning = zhStrings["la.status.running"]?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        if lower == "running" || (!zhRunning.isEmpty && trimmed == zhRunning) {
            return activeSubBotCount > 0 ? .subBots : .thinking
        }

        // Sub-bot coordination summaries ("1 sub-bot working", "2 sub-bots · ...", or localized equivalents)
        let zhSubBotSuffix = (zhStrings["la.status.subBotMany"] ?? "")
            .replacingOccurrences(of: "%d", with: "")
            .trimmingCharacters(in: .whitespacesAndNewlines)
        let zhSubBotMid = (zhStrings["la.task.many"] ?? "")
            .replacingOccurrences(of: "%d", with: "")
            .trimmingCharacters(in: .whitespacesAndNewlines)
        if lower.contains("sub-bot working") || lower.contains("sub-bots working") || lower.contains("sub-bots ·")
            || (!zhSubBotSuffix.isEmpty && trimmed.contains(zhSubBotSuffix))
            || (!zhSubBotMid.isEmpty && trimmed.contains("\(zhSubBotMid) ·")) {
            return .subBots
        }

        // Extract tool expression from "Running <expr>", "<alias>: Running <expr>", or localized equivalents
        let rawExpr: String
        let hasExplicitRunPrefix: Bool
        let zhRunSpace = zhRunning.isEmpty ? "" : "\(zhRunning) "
        let zhColonRunSpace = zhRunning.isEmpty ? "" : "\u{FF1A}\(zhRunning) "
        if trimmed.lowercased().hasPrefix("running ") {
            rawExpr = String(trimmed.dropFirst("running ".count)).trimmingCharacters(in: .whitespacesAndNewlines)
            hasExplicitRunPrefix = true
        } else if !zhRunSpace.isEmpty && trimmed.hasPrefix(zhRunSpace) {
            rawExpr = String(trimmed.dropFirst(zhRunSpace.count)).trimmingCharacters(in: .whitespacesAndNewlines)
            hasExplicitRunPrefix = true
        } else if let r = trimmed.range(of: ": Running ", options: .caseInsensitive) {
            rawExpr = String(trimmed[r.upperBound...]).trimmingCharacters(in: .whitespacesAndNewlines)
            hasExplicitRunPrefix = true
        } else if !zhColonRunSpace.isEmpty, let r = trimmed.range(of: zhColonRunSpace) {
            rawExpr = String(trimmed[r.upperBound...]).trimmingCharacters(in: .whitespacesAndNewlines)
            hasExplicitRunPrefix = true
        } else {
            rawExpr = trimmed
            hasExplicitRunPrefix = false
        }

        guard !rawExpr.isEmpty else { return .thinking }
        if let classified = classifyToolExpression(rawExpr) {
            return classified
        }
        return hasExplicitRunPrefix ? .extensionTool : .thinking
    }

    static func classifyToolExpression(_ expr: String) -> PebbleLiveActivityToolKind? {
        let cleaned = expr.trimmingCharacters(in: CharacterSet.whitespacesAndNewlines.union(CharacterSet(charactersIn: "`\"'")))
        guard !cleaned.isEmpty else { return nil }
        let firstWord = cleaned.split(whereSeparator: { $0.isWhitespace }).first.map(String.init) ?? cleaned
        let token = firstWord
            .trimmingCharacters(in: CharacterSet(charactersIn: "`\"'(),;"))
            .replacingOccurrences(of: ":", with: ":", options: [])
        let lowerFull = token.lowercased().trimmingCharacters(in: CharacterSet(charactersIn: ":"))
        guard !lowerFull.isEmpty else { return nil }

        // Explicit MCP / plugin / extension prefixes
        if lowerFull.hasPrefix("mcp__") || lowerFull.hasPrefix("mcp:") || lowerFull.hasPrefix("mcp.")
            || lowerFull.hasPrefix("custom_mcp") || lowerFull.hasPrefix("pebble_mcp")
            || lowerFull.hasPrefix("plugin__") || lowerFull.hasPrefix("plugin:")
            || explicitExtensionTokens.contains(lowerFull) {
            return .extensionTool
        }

        // Handle slash paths (/bin/zsh -> zsh) and non-MCP namespaces (default_api:read_file -> read_file)
        let slashBase = lowerFull.split(separator: "/").last.map(String.init) ?? lowerFull
        let colonLeaf = slashBase.split(separator: ":").last.map(String.init) ?? slashBase
        let dotLeaf = colonLeaf.split(separator: ".").last.map(String.init) ?? colonLeaf
        let candidates = [lowerFull, slashBase, colonLeaf, dotLeaf]

        for c in candidates where browsingTokens.contains(c) { return .browsing }
        for c in candidates where subBotTokens.contains(c) { return .subBots }
        for c in candidates where searchingTokens.contains(c) { return .searching }
        for c in candidates where readingTokens.contains(c) { return .reading }
        for c in candidates where editingTokens.contains(c) { return .editing }
        for c in candidates where terminalTokens.contains(c) { return .terminal }

        // Substring heuristics for compound camelCase/snake_case tool names (e.g. search_workspace, edit_notebook)
        if colonLeaf.contains("web") && (colonLeaf.contains("search") || colonLeaf.contains("fetch") || colonLeaf.contains("browse")) {
            return .browsing
        }
        if colonLeaf.contains("browser") { return .browsing }
        if colonLeaf.contains("subagent") || colonLeaf.contains("sub_bot") || colonLeaf.contains("subbot") { return .subBots }
        if colonLeaf.contains("search") || colonLeaf.contains("grep") || colonLeaf.contains("glob") { return .searching }
        if colonLeaf.hasPrefix("read_") || colonLeaf.hasSuffix("_read") || colonLeaf.hasPrefix("view_") || colonLeaf.hasPrefix("list_") {
            return .reading
        }
        if colonLeaf.hasPrefix("edit_") || colonLeaf.hasSuffix("_edit") || colonLeaf.hasPrefix("write_") || colonLeaf.contains("patch") {
            return .editing
        }
        if colonLeaf.contains("bash") || colonLeaf.contains("shell") || colonLeaf.contains("terminal") || colonLeaf.hasPrefix("run_") || colonLeaf.hasPrefix("exec_") {
            return .terminal
        }

        return nil
    }

    static func localizedValues(_ key: String) -> [String] {
        allLocalizedStrings.compactMap { $0[key]?.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }
    }

    static func localizedZhValue(_ key: String) -> String? {
        zhStrings[key]?.trimmingCharacters(in: .whitespacesAndNewlines)
    }
}

enum PebbleLiveActivityText {
    static func stripRunningPrefix(_ raw: String) -> String {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return "" }
        if trimmed.lowercased().hasPrefix("running ") {
            return String(trimmed.dropFirst("running ".count)).trimmingCharacters(in: .whitespacesAndNewlines)
        }
        if let zhRun = PebbleLiveActivityToolKind.localizedZhValue("la.status.running"), !zhRun.isEmpty {
            let prefix = "\(zhRun) "
            if trimmed.hasPrefix(prefix) {
                return String(trimmed.dropFirst(prefix.count)).trimmingCharacters(in: .whitespacesAndNewlines)
            }
        }
        return trimmed
    }

    static func isRedundantGenericStatus(_ raw: String, hasSubBots: Bool) -> Bool {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty { return true }
        let lower = trimmed.lowercased()
        var generic: Set<String> = [
            "thinking…", "thinking...", "thinking",
            "running", "queued"
        ]
        for key in ["la.status.thinking", "la.status.running", "la.status.queued"] {
            if let val = PebbleLiveActivityToolKind.localizedZhValue(key)?.lowercased(), !val.isEmpty {
                generic.insert(val)
                let bare = val.trimmingCharacters(in: CharacterSet(charactersIn: ".…"))
                if !bare.isEmpty {
                    generic.insert(bare)
                    generic.insert(bare + "...")
                }
            }
        }
        if generic.contains(lower) { return true }
        if hasSubBots {
            if lower.contains("sub-bot working") || lower.contains("sub-bots working") || lower.contains("sub-bots ·") {
                return true
            }
            if let zhMany = PebbleLiveActivityToolKind.localizedZhValue("la.status.subBotMany") {
                let suffix = zhMany.replacingOccurrences(of: "%d", with: "").trimmingCharacters(in: .whitespacesAndNewlines)
                if !suffix.isEmpty && trimmed.contains(suffix) { return true }
            }
            if let zhTask = PebbleLiveActivityToolKind.localizedZhValue("la.task.many") {
                let mid = zhTask.replacingOccurrences(of: "%d", with: "").trimmingCharacters(in: .whitespacesAndNewlines)
                if !mid.isEmpty && trimmed.contains("\(mid) ·") { return true }
            }
        }
        return false
    }

    static func compactActionTarget(_ raw: String) -> String {
        let stripped = stripRunningPrefix(raw)
        guard !stripped.isEmpty else { return "" }
        let parts = stripped.split(maxSplits: 1, whereSeparator: { $0.isWhitespace })
        if parts.count == 2 {
            let cmd = String(parts[0])
            let arg = String(parts[1]).trimmingCharacters(in: .whitespacesAndNewlines)
            // Shorten deep filesystem paths to parent/file or file so the meaningful target is never truncated off
            if arg.contains("/") && !arg.contains(" ") && arg.count > 26 {
                let comps = arg.split(separator: "/").map(String.init)
                if comps.count >= 2 {
                    let tail = comps.suffix(2).joined(separator: "/")
                    let shortTail = tail.count > 28 ? (comps.last ?? tail) : tail
                    return "\(shortToolChipLabel(cmd)) · \(shortTail)"
                }
            }
            return "\(shortToolChipLabel(cmd)) \(arg)"
        }
        return stripped
    }

    static func shortToolChipLabel(_ raw: String) -> String {
        let cleaned = stripRunningPrefix(raw)
            .trimmingCharacters(in: CharacterSet.whitespacesAndNewlines.union(CharacterSet(charactersIn: "`\"'")))
        guard !cleaned.isEmpty else { return "" }
        let first = cleaned.split(whereSeparator: { $0.isWhitespace }).first.map(String.init) ?? cleaned
        var token = first.trimmingCharacters(in: CharacterSet(charactersIn: "`\"'(),;:"))
        if token.contains("/") {
            token = token.split(separator: "/").last.map(String.init) ?? token
        }
        if token.lowercased().hasPrefix("mcp__") {
            let segs = token.split(separator: "_", omittingEmptySubsequences: true).map(String.init)
            if let last = segs.last, !last.isEmpty { token = last }
        } else if token.contains(":") {
            token = token.split(separator: ":").last.map(String.init) ?? token
        }
        if token.count > 16 {
            return String(token.prefix(15)) + "…"
        }
        return token
    }

    private static let takeoverURLRegex = try? NSRegularExpression(pattern: #"https?://[^\s)\]>,"']+"#, options: [.caseInsensitive])
    private static let takeoverParenPathRegex = try? NSRegularExpression(pattern: #"\s*\(\s*(?:(?:/[A-Za-z0-9._~@%+-]+){3,}(?:/[^\s)\]>,"']*)?|[A-Za-z]:\\(?:[^\s\\)\]>,"']+\\){2,}[^\s)\]>,"']*)\s*\)"#, options: [])
    private static let takeoverUnixPathRegex = try? NSRegularExpression(pattern: #"(?:/[A-Za-z0-9._~@%+-]+){3,}(?:/[^\s)\]>,"']*)?"#, options: [])
    private static let takeoverWinPathRegex = try? NSRegularExpression(pattern: #"[A-Za-z]:\\(?:[^\s\\)\]>,"']+\\){2,}[^\s)\]>,"']*"#, options: [])
    private static let takeoverEmptyParensRegex = try? NSRegularExpression(pattern: #"\(\s*\)|\[\s*\]"#, options: [])
    private static let takeoverMultiSpaceRegex = try? NSRegularExpression(pattern: #"\s+"#, options: [])

    static func compactTakeoverReason(_ raw: String, maxChars: Int = 120) -> String {
        var s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !s.isEmpty else { return "" }

        if let re = takeoverURLRegex {
            let matches = re.matches(in: s, range: NSRange(s.startIndex..., in: s))
            for m in matches.reversed() {
                guard let r = Range(m.range, in: s) else { continue }
                let token = String(s[r])
                let trimmed = token.trimmingCharacters(in: CharacterSet(charactersIn: ".,;:!?"))
                let suffix = String(token.dropFirst(trimmed.count))
                if let url = URL(string: trimmed), let host = url.host?.lowercased(), !host.isEmpty {
                    let cleanHost = host.hasPrefix("www.") ? String(host.dropFirst(4)) : host
                    s.replaceSubrange(r, with: cleanHost + suffix)
                }
            }
        }

        if let re = takeoverParenPathRegex {
            s = re.stringByReplacingMatches(in: s, range: NSRange(s.startIndex..., in: s), withTemplate: "")
        }

        for re in [takeoverUnixPathRegex, takeoverWinPathRegex].compactMap({ $0 }) {
            let matches = re.matches(in: s, range: NSRange(s.startIndex..., in: s))
            for m in matches.reversed() {
                guard let r = Range(m.range, in: s) else { continue }
                let token = String(s[r])
                let clean = token.trimmingCharacters(in: CharacterSet(charactersIn: "/\\.,;:!?"))
                let sep: Character = clean.contains("\\") ? "\\" : "/"
                let base = clean.split(separator: sep).last.map(String.init) ?? ""
                let replacement = (!base.isEmpty && base.count <= 36) ? base : ""
                s.replaceSubrange(r, with: replacement)
            }
        }

        if let re = takeoverEmptyParensRegex {
            s = re.stringByReplacingMatches(in: s, range: NSRange(s.startIndex..., in: s), withTemplate: "")
        }
        if let re = takeoverMultiSpaceRegex {
            s = re.stringByReplacingMatches(in: s, range: NSRange(s.startIndex..., in: s), withTemplate: " ")
        }
        s = s.trimmingCharacters(in: .whitespacesAndNewlines)
        if maxChars > 0, s.count > maxChars {
            return String(s.prefix(maxChars - 1)).trimmingCharacters(in: .whitespacesAndNewlines) + "…"
        }
        return s
    }
}

enum PebbleSharedStore {
    static let pendingInterruptDarwinName = "ai.pebble.pendingInterrupt"
    static let pendingInterruptNotification = Notification.Name("ai.pebble.pendingInterrupt")

    static var appGroupID: String {
        let bundleID = Bundle.main.bundleIdentifier ?? "local.pebble.mobile"
        for suffix in [".LiveActivity", ".NotificationService"] {
            if bundleID.hasSuffix(suffix) {
                let mainID = String(bundleID.dropLast(suffix.count))
                return "group.\(mainID)"
            }
        }
        return "group.\(bundleID)"
    }

    private static var defaults: UserDefaults? { UserDefaults(suiteName: appGroupID) }

    static func setPendingInterrupt(botId: String?) {
        defaults?.set(botId, forKey: "pendingInterruptBotId")
        defaults?.synchronize()
        if let botId, !botId.isEmpty {
            NotificationCenter.default.post(name: pendingInterruptNotification, object: nil)
            CFNotificationCenterPostNotification(CFNotificationCenterGetDarwinNotifyCenter(), CFNotificationName(pendingInterruptDarwinName as CFString), nil, nil, true)
        }
    }

    static func consumePendingInterrupt() -> String? {
        guard let id = defaults?.string(forKey: "pendingInterruptBotId"), !id.isEmpty else { return nil }
        defaults?.removeObject(forKey: "pendingInterruptBotId")
        return id
    }

    static func setPreferredLang(_ lang: String) {
        defaults?.set(lang, forKey: "preferredLang")
    }

    static func normalizeLocaleCode(_ raw: String) -> String {
        normalizeLocaleCodeOrNil(raw) ?? "en"
    }

    private static func normalizeLocaleCodeOrNil(_ raw: String) -> String? {
        let norm = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            .replacingOccurrences(of: "_", with: "-")
            .lowercased()
        guard !norm.isEmpty, norm != "system" else { return nil }
        if norm == "zh" || norm.hasPrefix("zh-") {
            let parts = norm.split(separator: "-")
            if parts.contains(where: { $0 == "hant" || $0 == "tw" || $0 == "hk" || $0 == "mo" }) {
                return "zh-TW"
            }
            return "zh-CN"
        }
        let primary = String(norm.split(separator: "-").first ?? Substring(norm))
        switch primary {
        case "en", "ja", "ko", "ru", "es", "fr", "de": return primary
        default: return nil
        }
    }

    static var preferredLang: String {
        if let saved = defaults?.string(forKey: "preferredLang"),
           let resolved = normalizeLocaleCodeOrNil(saved) {
            return resolved
        }
        for tag in Locale.preferredLanguages + Bundle.main.preferredLocalizations {
            if let matched = normalizeLocaleCodeOrNil(tag) {
                return matched
            }
        }
        return "en"
    }

    static var preferredLprojCode: String {
        switch preferredLang {
        case "zh-CN": return "zh-Hans"
        case "zh-TW": return "zh-Hant"
        default: return preferredLang
        }
    }

    static var isEnglish: Bool {
        preferredLang == "en"
    }
}

#if os(iOS)
struct InterruptBotIntent: LiveActivityIntent {
    static var title: LocalizedStringResource = "Interrupt Task"
    static var openAppWhenRun: Bool = true

    @Parameter(title: "Bot ID")
    var botId: String

    init() { self.botId = "" }
    init(botId: String) { self.botId = botId }

    func perform() async throws -> some IntentResult {
        if !botId.isEmpty { PebbleSharedStore.setPendingInterrupt(botId: botId) }
        return .result()
    }
}
#endif
