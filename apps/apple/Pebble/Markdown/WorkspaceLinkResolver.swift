import SwiftUI

enum MarkdownHrefKind: Equatable {
    case external
    case file
    case unsafe
}

enum ResolvedWorkspaceLink: Equatable {
    case file(String)
    case files(String)
    case unmappedFile(String)
}

enum WorkspaceLinkResolver {
    static let internalScheme = "pebble-link"

    static func classifyHref(_ rawUrl: String, allowMailto: Bool = true) -> MarkdownHrefKind {
        let trimmed = rawUrl.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return .unsafe }
        let lower = trimmed.lowercased()
        if lower.hasPrefix("http://") || lower.hasPrefix("https://") {
            return .external
        }
        if allowMailto && lower.hasPrefix("mailto:") {
            return .external
        }
        if lower.hasPrefix("file://") {
            return .file
        }
        if trimmed.hasPrefix("#") || trimmed.hasPrefix("//") {
            return .unsafe
        }
        if trimmed.unicodeScalars.contains(where: { $0.value < 0x20 }) {
            return .unsafe
        }
        let delimSet = CharacterSet(charactersIn: "/?#")
        let head: String
        if let r = trimmed.rangeOfCharacter(from: delimSet) {
            head = String(trimmed[..<r.lowerBound])
        } else {
            head = trimmed
        }
        if head.contains(":") {
            return .unsafe
        }
        return .file
    }

    static func parseLinkTarget(_ rawInsideParens: String) -> String {
        let trimmed = rawInsideParens.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return "" }
        if trimmed.hasPrefix("<"), let endAngle = trimmed.firstIndex(of: ">"), endAngle > trimmed.index(after: trimmed.startIndex) {
            return String(trimmed[trimmed.index(after: trimmed.startIndex)..<endAngle]).trimmingCharacters(in: .whitespacesAndNewlines)
        }
        let withoutTitle = stripOptionalTitle(trimmed)
        if withoutTitle.lowercased().hasPrefix("file://") {
            return withoutTitle
        }
        if let ws = withoutTitle.firstIndex(where: { $0.isWhitespace }) {
            return String(withoutTitle[..<ws])
        }
        return withoutTitle
    }

    static func makeExternalURL(_ raw: String) -> URL? {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        if let direct = URL(string: trimmed) {
            return direct
        }
        if #available(iOS 17.0, macOS 14.0, *) {
            if let encoded = URL(string: trimmed, encodingInvalidCharacters: true) {
                return encoded
            }
        }
        var allowed = CharacterSet.urlQueryAllowed
        allowed.insert(charactersIn: ":/?#[]@!$&'()*+,;=%")
        if let escaped = trimmed.addingPercentEncoding(withAllowedCharacters: allowed) {
            return URL(string: escaped)
        }
        return nil
    }

    static func makeInternalFileURL(_ rawHref: String) -> URL? {
        var comps = URLComponents()
        comps.scheme = internalScheme
        comps.host = "open"
        comps.queryItems = [URLQueryItem(name: "href", value: rawHref)]
        return comps.url
    }

    static func extractInternalFileHref(_ url: URL) -> String? {
        guard url.scheme?.lowercased() == internalScheme else { return nil }
        guard let comps = URLComponents(url: url, resolvingAgainstBaseURL: false) else { return nil }
        return comps.queryItems?.first(where: { $0.name == "href" })?.value
    }

    static func resolve(
        _ rawHref: String,
        botId: String?,
        botWorkspace: String?,
        currentFilePath: String? = nil
    ) -> ResolvedWorkspaceLink? {
        let trimmed = rawHref.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, classifyHref(trimmed, allowMailto: true) == .file else { return nil }

        let isFileURL = trimmed.lowercased().hasPrefix("file://")
        if !isFileURL {
            let rawPath = safePercentDecode(stripQueryAndHash(trimmed))
            let isExplicitDir = rawPath.hasSuffix("/") || rawPath == "." || rawPath == "./"
            let baseDir: String
            if let cur = currentFilePath, let slash = cur.lastIndex(of: "/") {
                baseDir = String(cur[..<slash])
            } else {
                baseDir = ""
            }
            let joined: String
            if rawPath.hasPrefix("/") || baseDir.isEmpty {
                joined = String(rawPath.drop(while: { $0 == "/" }))
            } else {
                joined = "\(baseDir)/\(rawPath)"
            }
            guard let cleanRel = normalizePathSegments(normalizeSlashes(joined)) else {
                return .unmappedFile(rawPath)
            }
            if cleanRel.isEmpty || isExplicitDir {
                return .files(cleanRel)
            }
            return .file(cleanRel)
        }

        let decoded = extractFileURLPath(trimmed)
        let isExplicitDir = decoded.hasSuffix("/")
        let cleanAbs = trimTrailingSlash(decoded)
        let wsNorm = (botWorkspace ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            ? ""
            : trimTrailingSlash(normalizeSlashes((botWorkspace ?? "").trimmingCharacters(in: .whitespacesAndNewlines)))
        let cleanBotId = (botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)

        var mappedRel: String? = nil
        if !wsNorm.isEmpty {
            if cleanAbs == wsNorm {
                mappedRel = ""
            } else if cleanAbs.hasPrefix(wsNorm + "/") {
                mappedRel = String(cleanAbs.dropFirst(wsNorm.count + 1))
            } else {
                let wsParent = parentDirOf(wsNorm)
                let sharedRoot = wsParent.isEmpty ? "" : "\(wsParent)/_shared"
                if !sharedRoot.isEmpty {
                    if cleanAbs == sharedRoot {
                        mappedRel = "_shared"
                    } else if cleanAbs.hasPrefix(sharedRoot + "/") {
                        mappedRel = "_shared/" + String(cleanAbs.dropFirst(sharedRoot.count + 1))
                    }
                }
            }
        }

        if mappedRel == nil {
            let sharedMarker = "/workspaces/_shared/"
            if let r = cleanAbs.range(of: sharedMarker) {
                mappedRel = "_shared/" + String(cleanAbs[r.upperBound...])
            } else if cleanAbs.hasSuffix("/workspaces/_shared") {
                mappedRel = "_shared"
            } else if !cleanBotId.isEmpty {
                let botMarker = "/workspaces/\(cleanBotId)/"
                if let r = cleanAbs.range(of: botMarker) {
                    mappedRel = String(cleanAbs[r.upperBound...])
                } else if cleanAbs.hasSuffix("/workspaces/\(cleanBotId)") {
                    mappedRel = ""
                }
            }
        }

        guard let mapped = mappedRel, let cleanRel = normalizePathSegments(mapped) else {
            return .unmappedFile(decoded)
        }
        if isExplicitDir || cleanRel.isEmpty || cleanRel == "_shared" {
            return .files(cleanRel)
        }
        return .file(cleanRel)
    }

    private static func stripOptionalTitle(_ s: String) -> String {
        for quote in ["\"", "'"] {
            if s.hasSuffix(quote), s.count >= 3 {
                let withoutLast = s.dropLast()
                if let openIdx = withoutLast.lastIndex(of: Character(quote)), openIdx > s.startIndex {
                    let prevIdx = s.index(before: openIdx)
                    if s[prevIdx].isWhitespace {
                        return String(s[..<prevIdx]).trimmingCharacters(in: .whitespacesAndNewlines)
                    }
                }
            }
        }
        return s
    }

    private static func stripQueryAndHash(_ s: String) -> String {
        let noHash = s.firstIndex(of: "#").map { String(s[..<$0]) } ?? s
        return noHash.firstIndex(of: "?").map { String(noHash[..<$0]) } ?? noHash
    }

    private static func safePercentDecode(_ s: String) -> String {
        s.removingPercentEncoding ?? s
    }

    private static func normalizeSlashes(_ p: String) -> String {
        var s = p.replacingOccurrences(of: "\\", with: "/")
        while s.contains("//") {
            s = s.replacingOccurrences(of: "//", with: "/")
        }
        return s
    }

    private static func extractFileURLPath(_ rawHref: String) -> String {
        var rest = rawHref.trimmingCharacters(in: .whitespacesAndNewlines)
        if rest.lowercased().hasPrefix("file://") {
            rest = String(rest.dropFirst(7))
        }
        if rest.lowercased().hasPrefix("localhost/") {
            rest = String(rest.dropFirst(9))
        }
        rest = stripQueryAndHash(rest)
        rest = safePercentDecode(rest)
        rest = normalizeSlashes(rest)
        if rest.count >= 4 {
            let chars = Array(rest)
            if chars[0] == "/", chars[1].isLetter, chars[2] == ":", chars[3] == "/" {
                rest = String(rest.dropFirst())
            }
        }
        return rest
    }

    private static func trimTrailingSlash(_ p: String) -> String {
        guard p.count > 1 else { return p }
        var s = p
        while s.count > 1 && s.hasSuffix("/") {
            s.removeLast()
        }
        return s
    }

    private static func parentDirOf(_ p: String) -> String {
        let clean = trimTrailingSlash(p)
        guard let idx = clean.lastIndex(of: "/"), idx > clean.startIndex else { return "" }
        return String(clean[..<idx])
    }

    private static func normalizePathSegments(_ rel: String) -> String? {
        var out: [String] = []
        for rawPart in rel.split(separator: "/", omittingEmptySubsequences: true) {
            let part = String(rawPart)
            if part == "." { continue }
            if part == ".." {
                if out.isEmpty { return nil }
                out.removeLast()
                continue
            }
            out.append(part)
        }
        return out.joined(separator: "/")
    }
}

struct MarkdownMessageContext: Equatable {
    var role: String? = nil
    var originHost: String? = nil
    var taskId: String? = nil
}

private struct MarkdownFileLinkHandlerKey: EnvironmentKey {
    static let defaultValue: ((String) -> Void)? = nil
}

private struct MarkdownLoopbackLinkHandlerKey: EnvironmentKey {
    static let defaultValue: ((ParsedLoopbackLink, MarkdownMessageContext) -> Void)? = nil
}

private struct MarkdownMessageContextKey: EnvironmentKey {
    static let defaultValue = MarkdownMessageContext()
}

extension EnvironmentValues {
    var markdownFileLinkHandler: ((String) -> Void)? {
        get { self[MarkdownFileLinkHandlerKey.self] }
        set { self[MarkdownFileLinkHandlerKey.self] = newValue }
    }

    var markdownLoopbackLinkHandler: ((ParsedLoopbackLink, MarkdownMessageContext) -> Void)? {
        get { self[MarkdownLoopbackLinkHandlerKey.self] }
        set { self[MarkdownLoopbackLinkHandlerKey.self] = newValue }
    }

    var markdownMessageContext: MarkdownMessageContext {
        get { self[MarkdownMessageContextKey.self] }
        set { self[MarkdownMessageContextKey.self] = newValue }
    }
}

private struct HubMarkdownFileLinksModifier: ViewModifier {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    var botId: String
    var currentFilePath: String? = nil

    private var showDevicePicker: Binding<Bool> {
        Binding(
            get: { hub.pendingIntranetPick != nil },
            set: { if !$0 { hub.pendingIntranetPick = nil } }
        )
    }

    func body(content: Content) -> some View {
        let prompt = hub.pendingIntranetPick
        content
            .environment(\.markdownFileLinkHandler) { rawHref in
                let targetBotId = botId.isEmpty ? (router.selected ?? "") : botId
                let botWorkspace = hub.bots.first(where: { $0.id == targetBotId })?.workspace
                guard let resolved = WorkspaceLinkResolver.resolve(
                    rawHref,
                    botId: targetBotId,
                    botWorkspace: botWorkspace,
                    currentFilePath: currentFilePath
                ) else { return }
                switch resolved {
                case let .file(relPath):
                    guard !targetBotId.isEmpty else { return }
                    let tab = StageStateOps.fileTab(path: relPath)
                    router.openStage(botId: targetBotId, tab: tab, replaceNew: false)
                case let .files(relPath):
                    guard !targetBotId.isEmpty else { return }
                    let base = StageStateOps.basename(of: relPath)
                    let title = base.isEmpty ? hub.t("stageFilesTab") : base
                    let tab = StageStateOps.filesTab(title: title, path: relPath)
                    router.openStage(botId: targetBotId, tab: tab, replaceNew: false)
                case let .unmappedFile(path):
                    copyToClipboard(path)
                    hub.showToast(hub.t("filePathCopied"))
                }
            }
            .environment(\.markdownLoopbackLinkHandler) { loopback, ctx in
                let targetBotId = botId.isEmpty ? (router.selected ?? "") : botId
                hub.routeLoopbackLink(
                    loopback,
                    botId: targetBotId,
                    taskId: ctx.taskId,
                    messageRole: ctx.role,
                    originHost: ctx.originHost,
                    router: router
                )
            }
            .confirmationDialog(
                hub.t("intranetPickDeviceTitle", ["port": "\(prompt?.port ?? 0)"]),
                isPresented: showDevicePicker,
                titleVisibility: .visible
            ) {
                if let prompt {
                    ForEach(prompt.candidates) { svc in
                        let suffix = (svc.title?.isEmpty == false) ? " · \(svc.title!)" : ""
                        Button("\(svc.deviceName) (:\(svc.port))\(suffix)") {
                            let tab = StageStateOps.browserTab(
                                target: svc.target,
                                port: svc.port,
                                deviceName: svc.deviceName,
                                title: svc.title,
                                path: prompt.path,
                                botId: prompt.botId,
                                defaultTitle: hub.t("stageBrowserTab")
                            )
                            hub.pendingIntranetPick = nil
                            router.openStage(botId: prompt.botId, tab: tab, replaceNew: false)
                        }
                    }
                }
                Button(hub.t("cancel"), role: .cancel) {
                    hub.pendingIntranetPick = nil
                }
            }
    }
}

extension View {
    func hubMarkdownFileLinks(botId: String, currentFilePath: String? = nil) -> some View {
        modifier(HubMarkdownFileLinksModifier(botId: botId, currentFilePath: currentFilePath))
    }
}
