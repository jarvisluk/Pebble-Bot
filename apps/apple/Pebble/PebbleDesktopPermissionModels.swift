// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/PebbleDesktopPermissionModels.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-apple-mesh.sh to update.

import Foundation

public enum PebbleDesktopPermissionStatus: String, Equatable, Sendable {
    case granted
    case denied
    case notDetermined
    case requested
    case notRequired
    case unsupported

    public init(rawBackendStatus raw: String) {
        switch raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
        case "granted":
            self = .granted
        case "denied":
            self = .denied
        case "requested":
            self = .requested
        case "not_required", "not-required":
            self = .notRequired
        case "unsupported":
            self = .unsupported
        default:
            self = .notDetermined
        }
    }
}

public struct PebbleDesktopPermissionItem: Codable, Identifiable, Equatable, Sendable {
    public var id: String
    public var name: String
    public var description: String
    public var status: String
    public var canPrompt: Bool?
    public var canOpenSettings: Bool?
    public var needsRestart: Bool?

    public init(
        id: String,
        name: String,
        description: String = "",
        status: String = "not_determined",
        canPrompt: Bool? = nil,
        canOpenSettings: Bool? = nil,
        needsRestart: Bool? = nil
    ) {
        self.id = id
        self.name = name
        self.description = description
        self.status = status
        self.canPrompt = canPrompt
        self.canOpenSettings = canOpenSettings
        self.needsRestart = needsRestart
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? id
        description = try c.decodeIfPresent(String.self, forKey: .description) ?? ""
        status = try c.decodeIfPresent(String.self, forKey: .status) ?? "not_determined"
        canPrompt = try c.decodeIfPresent(Bool.self, forKey: .canPrompt)
        canOpenSettings = try c.decodeIfPresent(Bool.self, forKey: .canOpenSettings)
        needsRestart = try c.decodeIfPresent(Bool.self, forKey: .needsRestart)
    }

    public var permissionStatus: PebbleDesktopPermissionStatus {
        PebbleDesktopPermissionStatus(rawBackendStatus: status)
    }

    public var isGranted: Bool {
        permissionStatus == .granted
    }

    public var isNotRequired: Bool {
        permissionStatus == .notRequired || permissionStatus == .unsupported
    }

    public var isResolved: Bool {
        permissionStatus == .granted || permissionStatus == .requested || isNotRequired
    }

    public var isAdvanced: Bool {
        id == "full_disk_access"
    }
}

public struct PebbleDesktopPermissionsResponse: Codable, Equatable, Sendable {
    public var platform: String?
    public var bundlePath: String?
    public var bundleId: String?
    public var translocated: Bool?
    public var needsRestart: Bool?
    public var required: Bool?
    public var items: [PebbleDesktopPermissionItem]?

    public init(
        platform: String? = nil,
        bundlePath: String? = nil,
        bundleId: String? = nil,
        translocated: Bool? = nil,
        needsRestart: Bool? = nil,
        required: Bool? = nil,
        items: [PebbleDesktopPermissionItem]? = nil
    ) {
        self.platform = platform
        self.bundlePath = bundlePath
        self.bundleId = bundleId
        self.translocated = translocated
        self.needsRestart = needsRestart
        self.required = required
        self.items = items
    }
}

public struct PebbleDesktopPermissionRequestPayload: Encodable, Equatable, Sendable {
    public var target: String
    public var permission: String
    public var openSettings: Bool
    public var reset: Bool

    public init(target: String = "local", permission: String, openSettings: Bool, reset: Bool = false) {
        self.target = target
        self.permission = permission
        self.openSettings = openSettings
        self.reset = reset
    }
}

public struct PebbleDesktopPermissionRequestResult: Codable, Equatable, Sendable {
    public var ok: Bool?
    public var prompted: Bool?
    public var openedSettings: Bool?
    public var reset: Bool?
    public var needsRestart: Bool?
    public var platform: String?
    public var required: Bool?
    public var notRequired: Bool?
    public var item: PebbleDesktopPermissionItem?
    public var items: [PebbleDesktopPermissionItem]?

    public init(
        ok: Bool? = nil,
        prompted: Bool? = nil,
        openedSettings: Bool? = nil,
        reset: Bool? = nil,
        needsRestart: Bool? = nil,
        platform: String? = nil,
        required: Bool? = nil,
        notRequired: Bool? = nil,
        item: PebbleDesktopPermissionItem? = nil,
        items: [PebbleDesktopPermissionItem]? = nil
    ) {
        self.ok = ok
        self.prompted = prompted
        self.openedSettings = openedSettings
        self.reset = reset
        self.needsRestart = needsRestart
        self.platform = platform
        self.required = required
        self.notRequired = notRequired
        self.item = item
        self.items = items
    }
}
