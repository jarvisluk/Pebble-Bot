import Foundation
#if canImport(DeveloperToolsSupport)
import DeveloperToolsSupport
#endif

#if SWIFT_PACKAGE
private let resourceBundle = Foundation.Bundle.module
#else
private class ResourceBundleClass {}
private let resourceBundle = Foundation.Bundle(for: ResourceBundleClass.self)
#endif

// MARK: - Color Symbols -

@available(iOS 17.0, macOS 14.0, tvOS 17.0, watchOS 10.0, *)
extension DeveloperToolsSupport.ColorResource {

}

// MARK: - Image Symbols -

@available(iOS 17.0, macOS 14.0, tvOS 17.0, watchOS 10.0, *)
extension DeveloperToolsSupport.ImageResource {

    /// The "HarnessIcon_agy" asset catalog image resource.
    static let harnessIconAgy = DeveloperToolsSupport.ImageResource(name: "HarnessIcon_agy", bundle: resourceBundle)

    /// The "HarnessIcon_claude" asset catalog image resource.
    static let harnessIconClaude = DeveloperToolsSupport.ImageResource(name: "HarnessIcon_claude", bundle: resourceBundle)

    /// The "HarnessIcon_codebuddy" asset catalog image resource.
    static let harnessIconCodebuddy = DeveloperToolsSupport.ImageResource(name: "HarnessIcon_codebuddy", bundle: resourceBundle)

    /// The "HarnessIcon_codex" asset catalog image resource.
    static let harnessIconCodex = DeveloperToolsSupport.ImageResource(name: "HarnessIcon_codex", bundle: resourceBundle)

    /// The "HarnessIcon_dsh" asset catalog image resource.
    static let harnessIconDsh = DeveloperToolsSupport.ImageResource(name: "HarnessIcon_dsh", bundle: resourceBundle)

    /// The "HarnessIcon_grok" asset catalog image resource.
    static let harnessIconGrok = DeveloperToolsSupport.ImageResource(name: "HarnessIcon_grok", bundle: resourceBundle)

    /// The "HarnessIcon_opencode" asset catalog image resource.
    static let harnessIconOpencode = DeveloperToolsSupport.ImageResource(name: "HarnessIcon_opencode", bundle: resourceBundle)

    /// The "HarnessIcon_pi" asset catalog image resource.
    static let harnessIconPi = DeveloperToolsSupport.ImageResource(name: "HarnessIcon_pi", bundle: resourceBundle)

    /// The "HarnessIcon_qoder" asset catalog image resource.
    static let harnessIconQoder = DeveloperToolsSupport.ImageResource(name: "HarnessIcon_qoder", bundle: resourceBundle)

    /// The "HarnessIcon_trae" asset catalog image resource.
    static let harnessIconTrae = DeveloperToolsSupport.ImageResource(name: "HarnessIcon_trae", bundle: resourceBundle)

    /// The "MenuBarIcon" asset catalog image resource.
    static let menuBarIcon = DeveloperToolsSupport.ImageResource(name: "MenuBarIcon", bundle: resourceBundle)

}

