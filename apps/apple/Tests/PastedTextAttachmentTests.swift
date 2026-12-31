import Foundation

@main
enum PastedTextAttachmentTests {
    private static var passed = 0
    private static var failed = 0

    private static func expectEqual<T: Equatable>(
        _ actual: T,
        _ expected: T,
        _ label: String,
        file: StaticString = #file,
        line: UInt = #line
    ) {
        if actual == expected {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr)
        }
    }

    private static func expectTrue(
        _ condition: Bool,
        _ label: String,
        file: StaticString = #file,
        line: UInt = #line
    ) {
        expectEqual(condition, true, label, file: file, line: line)
    }

    private static func fixedDate(hour: Int, minute: Int, second: Int) -> Date {
        var comps = DateComponents()
        comps.year = 2026
        comps.month = 4
        comps.day = 19
        comps.hour = hour
        comps.minute = minute
        comps.second = second
        return Calendar.current.date(from: comps) ?? Date()
    }

    static func main() {
        // 1. Thresholds & shouldConvertPastedText
        expectEqual(PastedTextAttachmentPolicy.pasteToAttachmentThreshold, 4_000, "paste threshold is 4000")
        expectEqual(PastedTextAttachmentPolicy.composerRevertMaxChars, 24_000, "revert cap is 24000")
        expectEqual(PastedTextAttachmentPolicy.pasteOverflowMinChars, 200, "overflow min is 200")
        expectEqual(PastedTextAttachmentPolicy.maxTextPreviewChars, 200_000, "preview cap is 200000")
        expectEqual(PastedTextAttachmentPolicy.maxTextAttachmentBytes, 50 * 1024 * 1024, "max attachment bytes is 50 MiB")

        expectEqual(PastedTextAttachmentPolicy.shouldConvertPastedText(String(repeating: "a", count: 3_999), currentDraftLength: 0), false, "3999 chars on empty draft stays inline")
        expectEqual(PastedTextAttachmentPolicy.shouldConvertPastedText(String(repeating: "a", count: 4_000), currentDraftLength: 0), true, "4000 chars on empty draft converts")
        expectEqual(PastedTextAttachmentPolicy.shouldConvertPastedText(String(repeating: " ", count: 5_000), currentDraftLength: 0), false, "whitespace-only paste stays inline")
        expectEqual(PastedTextAttachmentPolicy.shouldConvertPastedText(String(repeating: "a", count: 199), currentDraftLength: 3_950), false, "tiny 199-char paste does not convert on overflow")
        expectEqual(PastedTextAttachmentPolicy.shouldConvertPastedText(String(repeating: "a", count: 200), currentDraftLength: 3_800), true, "200-char paste reaching 4000 total converts")
        expectEqual(PastedTextAttachmentPolicy.shouldConvertPastedText(String(repeating: "a", count: 250), currentDraftLength: 3_700), false, "250-char paste staying under 4000 stays inline")

        // 2. Smart .md vs .txt detection
        expectEqual(
            PastedTextAttachmentPolicy.detectPastedTextFormat("Just a long plain paragraph without any special formatting at all.\nSecond line of prose."),
            .plainText,
            "plain prose detects as txt"
        )

        expectEqual(
            PastedTextAttachmentPolicy.detectPastedTextFormat("---\ntitle: Release Notes\nauthor: Forge\n---\nBody text here."),
            .markdown,
            "YAML frontmatter scores >= 3 and detects as md"
        )

        expectEqual(
            PastedTextAttachmentPolicy.detectPastedTextFormat("Here is code:\n```swift\nlet x = 1\n```\nDone."),
            .markdown,
            "closed fenced code block detects as md"
        )

        expectEqual(
            PastedTextAttachmentPolicy.detectPastedTextFormat("```python\ndef hello():\n    return 42\n"),
            .markdown,
            "unclosed fence with language tag scores 3 and detects as md"
        )

        expectEqual(
            PastedTextAttachmentPolicy.detectPastedTextFormat("```\nsome raw text\n"),
            .plainText,
            "single unclosed fence without language scores 2 and stays txt"
        )

        expectEqual(
            PastedTextAttachmentPolicy.detectPastedTextFormat("# Overview\nIntro text.\n## Details\nMore details."),
            .markdown,
            "two ATX headings detect as md"
        )

        expectEqual(
            PastedTextAttachmentPolicy.detectPastedTextFormat("# Single Heading\nPlain paragraph only."),
            .plainText,
            "single ATX heading alone scores 2 and stays txt"
        )

        expectEqual(
            PastedTextAttachmentPolicy.detectPastedTextFormat("# Plan\n- [x] Ship iOS\n- [ ] Ship macOS"),
            .markdown,
            "heading plus task list detects as md"
        )

        expectEqual(
            PastedTextAttachmentPolicy.detectPastedTextFormat("| Col A | Col B |\n| --- | ---: |\n| 1 | 2 |"),
            .markdown,
            "markdown table detects as md"
        )

        expectEqual(
            PastedTextAttachmentPolicy.detectPastedTextFormat("Check [Docs](https://example.com/docs) and [Guide](/guide/start)."),
            .markdown,
            "two markdown links detect as md"
        )

        expectEqual(
            PastedTextAttachmentPolicy.detectPastedTextFormat("- item one\n- item two\n- item three"),
            .plainText,
            "three bullets alone score 1 and stay txt"
        )

        expectEqual(
            PastedTextAttachmentPolicy.detectPastedTextFormat("# Summary\n> Important quote here."),
            .markdown,
            "heading plus single blockquote scores 3 and detects as md"
        )

        expectEqual(
            PastedTextAttachmentPolicy.detectPastedTextFormat("```\n# Not a heading\n## Still not a heading\n| a | b |\n|---|---|\n```\nPlain footer"),
            .markdown,
            "fenced block itself scores 3 while inner lines do not inflate non-fence signals"
        )

        // Negative guards: JSON, XML/HTML, and logs
        expectEqual(
            PastedTextAttachmentPolicy.detectPastedTextFormat("{\"title\": \"# Fake\", \"body\": \"[link](https://a.com)\"}"),
            .plainText,
            "JSON with markdown-like strings is guarded as txt"
        )

        expectEqual(
            PastedTextAttachmentPolicy.detectPastedTextFormat("<!DOCTYPE html>\n<html><body><h1>Hello</h1></body></html>"),
            .plainText,
            "HTML document is guarded as txt"
        )

        let logSample = """
        2026-04-19 10:00:01 INFO starting worker
        2026-04-19 10:00:02 WARN retrying `rpc` call
        2026-04-19 10:00:03 ERROR failed `dial` to peer
        2026-04-19 10:00:04 INFO shutdown complete
        """
        expectEqual(
            PastedTextAttachmentPolicy.detectPastedTextFormat(logSample),
            .plainText,
            "timestamped logs with backticks are guarded as txt"
        )

        let strongMdWithLogs = """
        2026-04-19 10:00:01 INFO log line 1
        2026-04-19 10:00:02 INFO log line 2
        2026-04-19 10:00:03 WARN log line 3
        2026-04-19 10:00:04 ERROR log line 4
        # Incident Report
        ## Root Cause
        | Service | Status |
        | --- | --- |
        | API | Down |
        """
        expectEqual(
            PastedTextAttachmentPolicy.detectPastedTextFormat(strongMdWithLogs),
            .markdown,
            "strong markdown score >= 5 overrides negative guard"
        )

        // 3. Readable filenames & deduplication
        let sampleTime = fixedDate(hour: 9, minute: 5, second: 42)
        expectEqual(
            PastedTextAttachmentPolicy.buildPastedTextFileName("# Release Plan: **v2.4** [Draft](https://x.com) ##\nBody", format: .markdown, existingNames: [], now: sampleTime),
            "Release-Plan-v2-4-Draft.md",
            "markdown ATX heading slug cleans inline markdown and punctuation"
        )

        let unicodeHeading = "# \u{53D1}\u{5E03}\u{8BA1}\u{5212} 2026\nBody"
        expectEqual(
            PastedTextAttachmentPolicy.buildPastedTextFileName(unicodeHeading, format: .markdown, existingNames: [], now: sampleTime),
            "\u{53D1}\u{5E03}\u{8BA1}\u{5212}-2026.md",
            "non-ASCII heading slug preserves Unicode letters"
        )

        let longHeading = "# " + String(repeating: "abcdefghij", count: 6)
        let cappedName = PastedTextAttachmentPolicy.buildPastedTextFileName(longHeading, format: .markdown, existingNames: [], now: sampleTime)
        expectTrue(cappedName.hasSuffix(".md") && cappedName.count <= 39, "heading slug capped at 36 chars + .md")

        expectEqual(
            PastedTextAttachmentPolicy.buildPastedTextFileName("No heading here", format: .markdown, existingNames: [], now: sampleTime),
            "pasted-note-090542.md",
            "markdown fallback filename uses HHmmss"
        )

        expectEqual(
            PastedTextAttachmentPolicy.buildPastedTextFileName("Plain text", format: .plainText, existingNames: [], now: sampleTime),
            "pasted-text-090542.txt",
            "plain text fallback filename uses HHmmss"
        )

        expectEqual(
            PastedTextAttachmentPolicy.buildPastedTextFileName("Plain text", format: .plainText, existingNames: ["pasted-text-090542.txt", "pasted-text-090542-2.txt"], now: sampleTime),
            "pasted-text-090542-3.txt",
            "duplicate filenames increment -2, -3"
        )

        // 4. Line count, compact char formatting, previewable detection
        expectEqual(PastedTextAttachmentPolicy.countTextLines(""), 0, "empty string has 0 lines")
        expectEqual(PastedTextAttachmentPolicy.countTextLines("hello"), 1, "single line")
        expectEqual(PastedTextAttachmentPolicy.countTextLines("a\nb\r\nc"), 3, "mixed LF and CRLF line count")
        expectEqual(PastedTextAttachmentPolicy.formatCompactCharCount(850), "850", "under 1K exact")
        expectEqual(PastedTextAttachmentPolicy.formatCompactCharCount(4_000), "4K", "exact 4K drops .0")
        expectEqual(PastedTextAttachmentPolicy.formatCompactCharCount(8_432), "8.4K", "under 10K shows 1 decimal")
        expectEqual(PastedTextAttachmentPolicy.formatCompactCharCount(12_345), "12K", "10K+ shows integer K")
        expectEqual(PastedTextAttachmentPolicy.formatCompactCharCount(1_250_000), "1.3M", "1M+ shows M")

        expectEqual(PastedTextAttachmentPolicy.isPreviewableTextAttachment(name: "notes.md", mimeType: "text/markdown", isImage: false), true, "md is previewable")
        expectEqual(PastedTextAttachmentPolicy.isPreviewableTextAttachment(name: "log.txt", mimeType: "text/plain", isImage: false), true, "txt is previewable")
        expectEqual(PastedTextAttachmentPolicy.isPreviewableTextAttachment(name: "page.html", mimeType: "text/html", isImage: false), false, "html stays on HTML preview")
        expectEqual(PastedTextAttachmentPolicy.isPreviewableTextAttachment(name: "photo.png", mimeType: "image/png", isImage: true), false, "images are not text previewable")
        expectEqual(PastedTextAttachmentPolicy.isPreviewableTextAttachment(name: "archive.zip", mimeType: "application/zip", isImage: false), false, "zip is not text previewable")
        expectEqual(PastedTextAttachmentPolicy.isMarkdownAttachment(name: "README.MD", mimeType: nil), true, "markdown extension case-insensitive")

        // 5. Revert checks, merge, preview slice, bounded mention scan
        expectEqual(PastedTextAttachmentPolicy.canRevertPastedTextToDraft(pastedTextLength: 20_000, currentDraftLength: 4_000), true, "24000 combined is revertable")
        expectEqual(PastedTextAttachmentPolicy.canRevertPastedTextToDraft(pastedTextLength: 20_001, currentDraftLength: 4_000), false, "24001 combined blocks revert")

        expectEqual(PastedTextAttachmentPolicy.mergeRevertedTextIntoDraft(existingDraft: "", revertedText: "hello"), "hello", "merge into empty draft")
        expectEqual(PastedTextAttachmentPolicy.mergeRevertedTextIntoDraft(existingDraft: "prefix", revertedText: "body"), "prefix\n\nbody", "merge inserts blank line")
        expectEqual(PastedTextAttachmentPolicy.mergeRevertedTextIntoDraft(existingDraft: "prefix\n", revertedText: "body"), "prefix\n\nbody", "merge after single newline completes blank line")
        expectEqual(PastedTextAttachmentPolicy.mergeRevertedTextIntoDraft(existingDraft: "prefix\n\n", revertedText: "body"), "prefix\n\nbody", "merge after double newline does not duplicate")

        let slice = PastedTextAttachmentPolicy.previewSlice(String(repeating: "x", count: 200_005))
        expectEqual(slice.isTruncated, true, "preview slice flags truncation above 200k")
        expectEqual(slice.text.count, 200_000, "preview slice caps at 200k")
        expectEqual(slice.totalChars, 200_005, "preview slice preserves total count")

        let longPrefix = String(repeating: "a", count: 500) + " @forge"
        let foundMention = PastedTextAttachmentPolicy.activeMentionRange(in: longPrefix)
        expectEqual(foundMention?.query, "forge", "bounded mention scan finds trailing mention")

        let tooFarMention = "@" + String(repeating: "x", count: 300)
        expectEqual(PastedTextAttachmentPolicy.activeMentionRange(in: tooFarMention)?.query, nil, "bounded mention scan stops after 256 chars")

        // 6. CRLF / CR / mixed line-ending format detection regression tests
        expectEqual(
            PastedTextAttachmentPolicy.detectPastedTextFormat("# Overview\r\nIntro text.\r\n## Details\r\nMore details."),
            .markdown,
            "CRLF markdown headings detect as md"
        )
        expectEqual(
            PastedTextAttachmentPolicy.detectPastedTextFormat("| Col A | Col B |\r\n| --- | ---: |\r\n| 1 | 2 |"),
            .markdown,
            "CRLF markdown table detects as md"
        )
        expectEqual(
            PastedTextAttachmentPolicy.detectPastedTextFormat("---\r\ntitle: Release Notes\r\nauthor: Forge\r\n---\r\nBody text here."),
            .markdown,
            "CRLF YAML frontmatter detects as md"
        )
        expectEqual(
            PastedTextAttachmentPolicy.detectPastedTextFormat("# Plan\r- [x] Ship iOS\r\n- [ ] Ship macOS\nDone."),
            .markdown,
            "mixed CR/CRLF/LF markdown detects as md"
        )
        expectEqual(
            PastedTextAttachmentPolicy.detectPastedTextFormat("2027-01-01 08:30:00 INFO ok\r\n2027-01-01 08:30:01 WARN check\r\n# Heading"),
            .plainText,
            "CRLF log-heavy text triggers negative guard and stays txt"
        )
        expectEqual(
            PastedTextAttachmentPolicy.detectPastedTextFormat("Just plain prose.\r\nSecond plain line.\rThird plain line."),
            .plainText,
            "CRLF/CR plain prose stays txt"
        )

        if failed > 0 {
            fputs("PastedTextAttachmentTests: \(passed) passed, \(failed) failed\n", stderr)
            exit(1)
        }
        print("PastedTextAttachmentTests: all \(passed) assertions passed")
    }
}
