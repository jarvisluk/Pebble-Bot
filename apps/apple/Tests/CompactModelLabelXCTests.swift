import XCTest
@testable import Pebble

final class CompactModelLabelXCTests: XCTestCase {
    func testResolveHarnessLogoVendor() {
        XCTAssertEqual(resolveHarnessLogoVendor("agy"), .google)
        XCTAssertEqual(resolveHarnessLogoVendor("  CLAUDE "), .anthropic)
        XCTAssertEqual(resolveHarnessLogoVendor("codex"), .openai)
        XCTAssertEqual(resolveHarnessLogoVendor("dsh"), .deepseek)
        XCTAssertEqual(resolveHarnessLogoVendor("grok"), .xai)
        XCTAssertNil(resolveHarnessLogoVendor("opencode"))
        XCTAssertNil(resolveHarnessLogoVendor("pi"))
        XCTAssertNil(resolveHarnessLogoVendor("codebuddy"))
        XCTAssertNil(resolveHarnessLogoVendor("qoder"))
        XCTAssertNil(resolveHarnessLogoVendor("trae"))
        XCTAssertNil(resolveHarnessLogoVendor("custom-acp"))
        XCTAssertNil(resolveHarnessLogoVendor(""))
        XCTAssertNil(resolveHarnessLogoVendor(nil))
    }

    func testFormatCompactModelLabelWithLogoMainstreamVendorsAndFallbacks() {
        // Gemini / Google
        XCTAssertEqual(formatCompactModelLabelWithLogo("Gemini Neon", harnessId: "agy"), "Neon")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Gemini Neon (Medium)", harnessId: "agy"), "Neon (Medium)")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Gemini 4 Neon", harnessId: "agy"), "4 Neon")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Gemini 2.5 Pro", harnessId: "agy"), "2.5 Pro")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Google Gemini 2.5 Pro", harnessId: "agy"), "2.5 Pro")
        XCTAssertEqual(formatCompactModelLabelWithLogo("google/gemini-2.5-pro", harnessId: "agy"), "2.5 Pro")
        XCTAssertEqual(formatCompactModelLabelWithLogo("openrouter/google/gemini-2.5-pro", hasVendorLogo: true), "2.5 Pro")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Google Gemma 3 27B", harnessId: "agy"), "Gemma 3 27B")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Gemini", harnessId: "agy"), "Gemini")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Gemini (High)", harnessId: "agy"), "Gemini (High)")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Gemini 2", harnessId: "agy"), "Gemini 2")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Google AI", harnessId: "agy"), "Google AI")

        // Claude / Anthropic
        XCTAssertEqual(formatCompactModelLabelWithLogo("Claude Sonnet 4.6", harnessId: "claude"), "Sonnet 4.6")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Claude 3.7 Sonnet", harnessId: "claude"), "3.7 Sonnet")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Claude Opus 4.6 (High)", harnessId: "claude"), "Opus 4.6 (High)")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Anthropic Claude Sonnet 4.6", harnessId: "claude"), "Sonnet 4.6")
        XCTAssertEqual(formatCompactModelLabelWithLogo("anthropic/claude-3-7-sonnet-20250219", hasVendorLogo: true), "3.7 Sonnet")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Claude", harnessId: "claude"), "Claude")

        // OpenAI / GPT / o3 / Codex
        XCTAssertEqual(formatCompactModelLabelWithLogo("OpenAI GPT-5.4", harnessId: "codex"), "GPT-5.4")
        XCTAssertEqual(formatCompactModelLabelWithLogo("openai/gpt-5.4", harnessId: "codex"), "GPT-5.4")
        XCTAssertEqual(formatCompactModelLabelWithLogo("GPT-5.4", harnessId: "codex"), "GPT-5.4")
        XCTAssertEqual(formatCompactModelLabelWithLogo("GPT-5.3 Codex", harnessId: "codex"), "GPT-5.3 Codex")
        XCTAssertEqual(formatCompactModelLabelWithLogo("OpenAI GPT-5.3 Codex", harnessId: "codex"), "GPT-5.3 Codex")
        XCTAssertEqual(formatCompactModelLabelWithLogo("OpenAI o3", harnessId: "codex"), "o3")
        XCTAssertEqual(formatCompactModelLabelWithLogo("OpenAI o3-mini", harnessId: "codex"), "o3-mini")
        XCTAssertEqual(formatCompactModelLabelWithLogo("o3", harnessId: "codex"), "o3")
        XCTAssertEqual(formatCompactModelLabelWithLogo("o4-mini", harnessId: "codex"), "o4-mini")
        XCTAssertEqual(formatCompactModelLabelWithLogo("OpenAI Codex", harnessId: "codex"), "Codex")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Codex Mini", harnessId: "codex"), "Codex Mini")
        XCTAssertEqual(formatCompactModelLabelWithLogo("ChatGPT 4o", harnessId: "codex"), "4o")

        // DeepSeek
        XCTAssertEqual(formatCompactModelLabelWithLogo("DeepSeek R1", harnessId: "dsh"), "R1")
        XCTAssertEqual(formatCompactModelLabelWithLogo("DeepSeek-V3", harnessId: "dsh"), "V3")
        XCTAssertEqual(formatCompactModelLabelWithLogo("DeepSeek V3.2", harnessId: "dsh"), "V3.2")
        XCTAssertEqual(formatCompactModelLabelWithLogo("deepseek/deepseek-r1", harnessId: "dsh"), "R1")
        XCTAssertEqual(formatCompactModelLabelWithLogo("magpie/acer/auto/deepseek-v4.1-flash", harnessId: "dsh"), "V4.1 Flash")
        XCTAssertEqual(formatCompactModelLabelWithLogo("DeepSeek AI", harnessId: "dsh"), "DeepSeek AI")
        XCTAssertEqual(formatCompactModelLabelWithLogo("DeepSeek", harnessId: "dsh"), "DeepSeek")

        // Qwen / Grok / Kimi / GLM / MiniMax / Meta / Mistral
        XCTAssertEqual(formatCompactModelLabelWithLogo("Qwen 3 Coder", hasVendorLogo: true), "3 Coder")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Qwen3 Coder", hasVendorLogo: true), "3 Coder")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Qwen3", hasVendorLogo: true), "Qwen3")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Qwen 3", hasVendorLogo: true), "Qwen 3")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Alibaba Qwen 3", hasVendorLogo: true), "Qwen 3")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Alibaba Qwen 3 Coder", hasVendorLogo: true), "3 Coder")
        XCTAssertEqual(formatCompactModelLabelWithLogo("qwen/qwen-3-coder", hasVendorLogo: true), "3 Coder")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Qwen2.5", hasVendorLogo: true), "2.5")
        XCTAssertEqual(formatCompactModelLabelWithLogo("QwenBot", hasVendorLogo: true), "QwenBot")

        XCTAssertEqual(formatCompactModelLabelWithLogo("Grok 3 Mini", harnessId: "grok"), "3 Mini")
        XCTAssertEqual(formatCompactModelLabelWithLogo("xAI Grok 3 Mini", harnessId: "grok"), "3 Mini")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Grok 3", harnessId: "grok"), "Grok 3")
        XCTAssertEqual(formatCompactModelLabelWithLogo("xAI Grok 3", harnessId: "grok"), "Grok 3")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Grokking", harnessId: "grok"), "Grokking")

        XCTAssertEqual(formatCompactModelLabelWithLogo("Kimi K2", hasVendorLogo: true), "K2")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Moonshot Kimi K2", hasVendorLogo: true), "K2")
        XCTAssertEqual(formatCompactModelLabelWithLogo("moonshot/kimi-k2", hasVendorLogo: true), "K2")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Kimi", hasVendorLogo: true), "Kimi")

        XCTAssertEqual(formatCompactModelLabelWithLogo("GLM-4.7", hasVendorLogo: true), "4.7")
        XCTAssertEqual(formatCompactModelLabelWithLogo("GLM 4.5 Air", hasVendorLogo: true), "4.5 Air")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Zhipu GLM-4.7", hasVendorLogo: true), "4.7")
        XCTAssertEqual(formatCompactModelLabelWithLogo("zhipu/glm-4.7", hasVendorLogo: true), "4.7")
        XCTAssertEqual(formatCompactModelLabelWithLogo("GLM-4", hasVendorLogo: true), "GLM-4")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Zhipu GLM-4", hasVendorLogo: true), "GLM-4")

        XCTAssertEqual(formatCompactModelLabelWithLogo("MiniMax M2.5", hasVendorLogo: true), "M2.5")
        XCTAssertEqual(formatCompactModelLabelWithLogo("MiniMax-01", hasVendorLogo: true), "MiniMax-01")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Meta Llama 3.3 70B", hasVendorLogo: true), "3.3 70B")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Meta Llama 3", hasVendorLogo: true), "Llama 3")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Mistral Large 2", hasVendorLogo: true), "Large 2")

        // Cross-vendor mismatch, generic icon / no logo, unknown models, and empty inputs
        XCTAssertEqual(formatCompactModelLabelWithLogo("Claude Sonnet 4.6", harnessId: "agy"), "Claude Sonnet 4.6")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Gemini Neon", harnessId: "claude"), "Gemini Neon")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Gemini Neon", harnessId: "opencode"), "Gemini Neon")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Gemini Neon", harnessId: "custom-acp"), "Gemini Neon")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Gemini Neon", hasVendorLogo: false), "Gemini Neon")
        XCTAssertEqual(formatCompactModelLabelWithLogo("my-custom-model", hasVendorLogo: true), "my-custom-model")
        XCTAssertEqual(formatCompactModelLabelWithLogo("Gemini ---", harnessId: "agy"), "Gemini ---")
        XCTAssertEqual(formatCompactModelLabelWithLogo("", hasVendorLogo: true), "")
        XCTAssertEqual(formatCompactModelLabelWithLogo("   ", hasVendorLogo: true), "")

        // End-to-end with splitCompactModelDisplay + thinking level
        let agyCatalog = ["gemini-neon-low", "gemini-neon-medium", "gemini-neon-high"]
        let agyNames = ["gemini-neon-medium": "Gemini Neon (Medium)"]
        let split = splitCompactModelDisplay("gemini-neon-medium", catalogModels: agyCatalog, displayNames: agyNames, fallback: "Default")
        XCTAssertEqual(split.label, "Gemini Neon")
        XCTAssertEqual(split.thinkingLevel, "medium")
        XCTAssertEqual(formatCompactModelLabelWithLogo(split.label, harnessId: "agy"), "Neon")
    }

    func testThinkingLevelLocalizationOptionsDecodingAndUnloadedCatalogFallback() throws {
        // Normalization covers aliases, separators, and case
        XCTAssertEqual(normalizeThinkingLevel("off"), "off")
        XCTAssertEqual(normalizeThinkingLevel("none"), "off")
        XCTAssertEqual(normalizeThinkingLevel("DISABLED"), "off")
        XCTAssertEqual(normalizeThinkingLevel("Auto"), "auto")
        XCTAssertEqual(normalizeThinkingLevel("default"), "default")
        XCTAssertEqual(normalizeThinkingLevel("minimal"), "minimal")
        XCTAssertEqual(normalizeThinkingLevel("med"), "medium")
        XCTAssertEqual(normalizeThinkingLevel("extra_high"), "xhigh")
        XCTAssertEqual(normalizeThinkingLevel("extra-high"), "xhigh")
        XCTAssertEqual(normalizeThinkingLevel("Extra High"), "xhigh")
        XCTAssertEqual(normalizeThinkingLevel("MAX"), "max")
        XCTAssertNil(normalizeThinkingLevel("custom_unknown"))

        // Verify zh-CN, zh-TW, and en dictionaries produce localized labels with zero English leakage
        let zhCNMap: [String: String] = [
            "defaultModelLabel": "默认",
            "thinkingLevel_off": "关闭",
            "thinkingLevel_auto": "自动",
            "thinkingLevel_minimal": "极低",
            "thinkingLevel_low": "低",
            "thinkingLevel_medium": "中",
            "thinkingLevel_high": "高",
            "thinkingLevel_xhigh": "极高",
            "thinkingLevel_max": "最高",
        ]
        let zhTWMap: [String: String] = [
            "defaultModelLabel": "預設",
            "thinkingLevel_off": "關閉",
            "thinkingLevel_auto": "自動",
            "thinkingLevel_minimal": "極低",
            "thinkingLevel_low": "低",
            "thinkingLevel_medium": "中",
            "thinkingLevel_high": "高",
            "thinkingLevel_xhigh": "極高",
            "thinkingLevel_max": "最高",
        ]
        let enMap: [String: String] = [
            "defaultModelLabel": "Default",
            "thinkingLevel_off": "Off",
            "thinkingLevel_auto": "Auto",
            "thinkingLevel_minimal": "Minimal",
            "thinkingLevel_low": "Low",
            "thinkingLevel_medium": "Medium",
            "thinkingLevel_high": "High",
            "thinkingLevel_xhigh": "Extra",
            "thinkingLevel_max": "Max",
        ]
        let tCN: (String) -> String = { zhCNMap[$0] ?? $0 }
        let tTW: (String) -> String = { zhTWMap[$0] ?? $0 }
        let tEN: (String) -> String = { enMap[$0] ?? $0 }

        XCTAssertEqual(formatThinkingLevelLabel("none", translate: tCN), "关闭")
        XCTAssertEqual(formatThinkingLevelLabel("auto", translate: tCN), "自动")
        XCTAssertEqual(formatThinkingLevelLabel("default", translate: tCN), "默认")
        XCTAssertEqual(formatThinkingLevelLabel("extra_high", translate: tCN), "极高")
        XCTAssertEqual(formatThinkingLevelLabel("tier_3", fallbackLabel: "Extra High", translate: tCN), "极高")
        XCTAssertEqual(resolveComposerThinkingLabel(compactThinkingLevel: nil, modelOptions: ["reasoningEffort": "extra-high"], translate: tCN), "极高")
        XCTAssertEqual(resolveComposerThinkingLabel(compactThinkingLevel: nil, modelOptions: ["variant": "auto"], translate: tCN), "自动")

        XCTAssertEqual(formatThinkingLevelLabel("none", translate: tTW), "關閉")
        XCTAssertEqual(formatThinkingLevelLabel("auto", translate: tTW), "自動")
        XCTAssertEqual(formatThinkingLevelLabel("default", translate: tTW), "預設")
        XCTAssertEqual(formatThinkingLevelLabel("minimal", translate: tTW), "極低")
        XCTAssertEqual(formatThinkingLevelLabel("Extra High", translate: tTW), "極高")
        XCTAssertEqual(resolveComposerThinkingLabel(compactThinkingLevel: nil, modelOptions: ["Effort": "none"], translate: tTW), "關閉")

        XCTAssertEqual(formatThinkingLevelLabel("auto", translate: tEN), "Auto")
        XCTAssertEqual(formatThinkingLevelLabel("extra_high", translate: tEN), "Extra")
        XCTAssertEqual(formatThinkingLevelLabel("none", translate: tEN), "Off")

        // ModelOptionDescriptor decodes Go backend "options" as well as "choices"
        let goJSON = Data(#"{"id":"effort","kind":"select","label":"Thinking level","options":[{"value":"low","label":"Low"},{"value":"xhigh","label":"Extra High"}]}"#.utf8)
        let decoded = try JSONDecoder().decode(ModelOptionDescriptor.self, from: goJSON)
        XCTAssertEqual(decoded.choices?.count, 2)
        XCTAssertEqual(resolveMatchedOptionChoiceValue("extra_high", choices: decoded.choices ?? [], isThinking: true), "xhigh")
        XCTAssertEqual(preserveThinkingOptionsForHarness(["effort": "extra_high"], nextDescriptors: [decoded]), ["effort": "xhigh"])

        // Unloaded catalog splits suffixed models cleanly while avoiding false positives on qwen-max / router-auto
        let unloadedHigh = splitCompactModelDisplay("gemini-4-neon-high", catalogModels: nil, displayNames: nil, fallback: "Default")
        XCTAssertEqual(unloadedHigh.label, "Gemini 4 Neon")
        XCTAssertEqual(unloadedHigh.thinkingLevel, "high")
        let colonMax = splitCompactModelDisplay("opus:max", catalogModels: [], displayNames: nil, fallback: "Default")
        XCTAssertEqual(colonMax.label, "Opus")
        XCTAssertEqual(colonMax.thinkingLevel, "max")
        let parenExtra = splitCompactModelDisplay("custom-id", catalogModels: [], displayNames: ["custom-id": "Gemini Neon (Extra High)"], fallback: "Default")
        XCTAssertEqual(parenExtra.label, "Gemini Neon")
        XCTAssertEqual(parenExtra.thinkingLevel, "xhigh")
        XCTAssertNil(splitCompactModelDisplay("qwen-max", catalogModels: [], displayNames: nil, fallback: "Default").thinkingLevel)
        XCTAssertNil(splitCompactModelDisplay("router-auto", catalogModels: [], displayNames: nil, fallback: "Default").thinkingLevel)
        XCTAssertEqual(stripParenthesizedThinkingLevel("Claude Opus 4.6 (Extra High)"), "Claude Opus 4.6")
        XCTAssertEqual(stripParenthesizedThinkingLevel("Gemini 4 Neon (Auto)"), "Gemini 4 Neon")
    }
}
