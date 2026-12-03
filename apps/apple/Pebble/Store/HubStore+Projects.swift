import Foundation

extension HubStore {
    // MARK: - Project Git History Sync

    var projectsSupported: Bool {
        supports("projects")
    }

    func projectErrorMessage(_ error: Error, fallback: String? = nil) -> String {
        _ = lang
        return projectErrText(error, fallback: fallback)
    }

    func projectItem(for id: String) -> ProjectItem? {
        projects.first(where: { $0.id == id })
    }

    func projectStatus(for id: String) -> ProjectStatus? {
        projectStatuses[id] ?? projectItem(for: id)?.mirror
    }

    private func upsertProjectItem(_ item: ProjectItem) {
        if let idx = projects.firstIndex(where: { $0.id == item.id }) {
            projects[idx] = item
        } else {
            projects.append(item)
        }
        if let mirror = item.mirror {
            projectStatuses[item.id] = mirror
        }
    }

    @discardableResult
    func refreshProjects(quiet: Bool = false) async throws -> [ProjectItem] {
        guard !baseURL.isEmpty else { return [] }
        if !quiet { projectsLoading = true }
        defer { if !quiet { projectsLoading = false } }
        let seq = connSeq
        do {
            let resp = try await performAPI { try await $0.listProjects() }
            guard seq == connSeq else { return projects }
            let list = resp.projects ?? []
            projects = list
            for item in list {
                if let mirror = item.mirror {
                    projectStatuses[item.id] = mirror
                }
            }
            let validIds = Set(list.map(\.id))
            projectStatuses = projectStatuses.filter { validIds.contains($0.key) }
            return list
        } catch let err as HubError where err.isUnsupportedCapability {
            markUnsupported("projects")
            if !quiet { throw err }
            return []
        }
    }

    @discardableResult
    func refreshProject(id: String) async throws -> ProjectItem {
        let seq = connSeq
        let item = try await performAPI { try await $0.getProject(id: id) }
        if seq == connSeq {
            upsertProjectItem(item)
        }
        return item
    }

    @discardableResult
    func refreshProjectStatus(id: String) async throws -> ProjectStatus {
        let seq = connSeq
        let st = try await performAPI { try await $0.getProjectStatus(id: id) }
        if seq == connSeq {
            projectStatuses[id] = st
            if let idx = projects.firstIndex(where: { $0.id == id }) {
                projects[idx].mirror = st
            }
        }
        return st
    }

    @discardableResult
    func createProject(_ request: ProjectCreateRequest) async throws -> ProjectItem {
        let seq = connSeq
        let item = try await performAPI { try await $0.createProject(request) }
        if seq == connSeq {
            upsertProjectItem(item)
            Task { _ = try? await self.refreshNodes() }
        }
        return item
    }

    @discardableResult
    func updateProject(id: String, _ request: ProjectUpdateRequest) async throws -> ProjectItem {
        let seq = connSeq
        let item = try await performAPI { try await $0.updateProject(id: id, request) }
        if seq == connSeq {
            upsertProjectItem(item)
        }
        return item
    }

    func deleteProject(id: String, deleteMirror: Bool) async throws {
        let seq = connSeq
        try await performAPI { try await $0.deleteProject(id: id, deleteMirror: deleteMirror) }
        if seq == connSeq {
            projects.removeAll { $0.id == id }
            projectStatuses.removeValue(forKey: id)
            projectsSyncingIds.remove(id)
        }
    }

    @discardableResult
    func attachProject(id: String, _ request: ProjectAttachRequest) async throws -> ProjectItem {
        let seq = connSeq
        let item = try await performAPI { try await $0.attachProject(id: id, request) }
        if seq == connSeq {
            upsertProjectItem(item)
            Task { _ = try? await self.refreshNodes() }
        }
        return item
    }

    @discardableResult
    func checkoutProject(id: String, _ request: ProjectCheckoutRequest) async throws -> ProjectCheckoutResult {
        let seq = connSeq
        let result = try await performAPI { try await $0.checkoutProject(id: id, request) }
        if seq == connSeq {
            async let p: ProjectItem? = try? refreshProject(id: id)
            async let n: Void? = try? refreshNodes()
            _ = await (p, n)
        }
        return result
    }

    @discardableResult
    func syncProject(id: String, _ request: ProjectSyncRequest = ProjectSyncRequest()) async throws -> ProjectSyncResponse {
        let seq = connSeq
        projectsSyncingIds.insert(id)
        defer { projectsSyncingIds.remove(id) }
        let resp = try await performAPI { try await $0.syncProject(id: id, request) }
        if seq == connSeq {
            async let p: ProjectItem? = try? refreshProject(id: id)
            async let st: ProjectStatus? = try? refreshProjectStatus(id: id)
            _ = await (p, st)
        }
        return resp
    }

    func syncAllProjects() async -> (synced: Int, failed: Int, lastError: Error?) {
        guard !projects.isEmpty else { return (0, 0, nil) }
        projectsSyncingAll = true
        defer { projectsSyncingAll = false }
        let ids = projects.map(\.id)
        var synced = 0
        var failed = 0
        var lastErr: Error? = nil
        for id in ids {
            do {
                let req = ProjectSyncRequest(
                    direction: "both",
                    fetchUpstream: projectItem(for: id)?.config.hasUpstream ?? false
                )
                let resp = try await syncProject(id: id, req)
                let nodeFailures = (resp.nodes ?? []).filter { !$0.ok }.count
                if nodeFailures > 0 {
                    failed += 1
                } else {
                    synced += 1
                }
            } catch {
                failed += 1
                lastErr = error
            }
        }
        _ = try? await refreshProjects(quiet: true)
        return (synced, failed, lastErr)
    }

    func fetchProjectLog(id: String, ref: String, limit: Int = 20) async throws -> ProjectLogResponse {
        try await performAPI { try await $0.getProjectLog(id: id, ref: ref, limit: limit) }
    }

    func fetchProjectDiff(id: String, from: String, to: String, maxBytes: Int? = nil) async throws -> ProjectDiffResult {
        try await performAPI { try await $0.getProjectDiff(id: id, from: from, to: to, maxBytes: maxBytes) }
    }
}
