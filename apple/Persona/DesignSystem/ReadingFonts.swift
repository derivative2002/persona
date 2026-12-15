import CoreText
import MarkdownUI
import PersonaKit
import PersonaWire
import SwiftUI
import UIKit

/// A local, reversible choice, independent of the interface style and of Dynamic Type.
nonisolated enum FontScheme: String, Sendable {
    case standard, songti

    static let key = "ui.fontScheme"
    @MainActor static var current = FontScheme(rawValue: UserDefaults.standard.string(forKey: key) ?? "") ?? .standard
}

@MainActor enum ReadingFonts {
    // Do not ask the OS to download a missing face. Some releases expose only the PostScript name.
    private static let songti = UIFont(name: "Songti SC", size: Theme.Level.body.size)
        ?? UIFont(name: "STSongti-SC-Regular", size: Theme.Level.body.size)

    private static let google: UIFont? = {
        if let url = Bundle.main.url(forResource: "GoogleSansCode", withExtension: "ttf") {
            CTFontManagerRegisterFontsForURL(url as CFURL, .process, nil)
        }
        return UIFont(name: "GoogleSansCode-Regular", size: Theme.Level.code.size)
    }()

    static var codeName: String? {
        guard FontScheme.current == .songti else { return nil }
        return google?.fontName ?? TerminalFont.jetbrains.font(size: Theme.Level.code.size, bold: false).fontName
    }

    /// A native cascade is important for symbols the primary face lacks, not just a missing font file.
    static func codeFont(size: CGFloat, bold: Bool = false) -> UIFont {
        guard FontScheme.current == .songti else {
            return .monospacedSystemFont(ofSize: size, weight: bold ? .bold : .regular)
        }
        let fallback = TerminalFont.jetbrains.font(size: size, bold: bold)
        guard let google else { return fallback }
        var descriptor = google.fontDescriptor.addingAttributes([.cascadeList: [fallback.fontDescriptor]])
        if bold { descriptor = descriptor.withSymbolicTraits(.traitBold) ?? descriptor }
        return UIFont(descriptor: descriptor, size: size)
    }

    /// The transparent selection overlay uses the original body font with the same CJK fallback.
    static func selectionBody(_ base: UIFont) -> UIFont {
        guard FontScheme.current == .songti, let songti else { return base }
        let descriptor = base.fontDescriptor.addingAttributes([.cascadeList: [songti.fontDescriptor]])
        return UIFont(descriptor: descriptor, size: base.pointSize)
    }

    static var code: Font {
        guard let codeName else { return Theme.Font.code }
        return .custom(codeName, size: Theme.Level.code.size, relativeTo: .footnote)
    }

    /// The file highlighter and document reader supply their own footnote-sized Text. Keep
    /// syntax colors and relative sizing, using JetBrains only for the glyphs Google lacks.
    private static let coverage = google.map { CTFontCopyCharacterSet($0 as CTFont) }
    private static let fallback = Font.custom(TerminalFont.jetbrains.font(size: Theme.Level.code.size, bold: false).fontName,
                                              size: Theme.Level.code.size, relativeTo: .footnote)

    static func highlighted(_ text: AttributedString) -> Text {
        guard FontScheme.current == .songti, let coverage else { return Text(text).font(code) }
        var output = text
        let chars = text.characters
        for i in chars.indices where !chars[i].isASCII {
            guard chars[i].unicodeScalars.contains(where: { !CFCharacterSetIsLongCharacterMember(coverage, $0.value) }) else { continue }
            output[i..<chars.index(after: i)].font = fallback
        }
        return Text(output).font(code)
    }

    static func plainCode(_ text: String) -> Text {
        FontScheme.current == .songti ? highlighted(AttributedString(text)) : Text(text).font(Theme.Font.code)
    }

    private static let chinese = try! NSRegularExpression(pattern: #"[\p{Han}\x{3000}-\x{303F}\x{FF01}-\x{FF60}]+"#)

    /// Apply a family only to Chinese runs. Setting the font of a whole Text also changes its English.
    static func prose(_ input: AttributedString, size: CGFloat? = nil, linkColor: Color = Theme.accent,
                      codeInk: Color? = nil) -> AttributedString {
        guard FontScheme.current == .songti else { return input }
        var result = input
        let song = songti.map { face in
            size.map { Font.custom(face.fontName, fixedSize: $0) }
                ?? Font.custom(face.fontName, size: Theme.Level.body.size, relativeTo: .body)
        }
        for run in input.runs {
            let range = run.range
            let intent = run.inlinePresentationIntent
            let isCode = intent?.contains(.code) == true || run.swiftUI.font == Theme.Font.code
            if let link = run.link, run.swiftUI.foregroundColor == nil, CodeCopyURL.parse(link) == nil {
                result[range].foregroundColor = linkColor
            } else if isCode, let codeInk, run.swiftUI.foregroundColor == nil {
                result[range].foregroundColor = codeInk
            }
            if isCode {
                if let size {
                    let points = ReplyMetrics.points(ReplyMetrics.inlineCode, of: size)
                    result[range].font = Font(codeFont(size: points) as CTFont)
                } else {
                    result[range].font = code
                }
                result[range].inlinePresentationIntent?.remove(.code)
                continue
            }
            guard let song else { continue }
            let text = String(input[range].characters)
            let matches = chinese.matches(in: text, range: NSRange(location: 0, length: text.utf16.count))
            guard !matches.isEmpty else { continue }
            var font = song
            if intent?.contains(.stronglyEmphasized) == true || run.swiftUI.font == Theme.Font.bodyStrong { font = font.weight(.semibold) }
            if intent?.contains(.emphasized) == true { font = font.italic() }
            let start = NSRange(range, in: input).location
            for match in matches {
                let offsets = NSRange(location: start + match.range.location, length: match.range.length)
                if let r = Range(offsets, in: result) { result[r].font = font }
            }
        }
        return result
    }

    // MarkdownUI accepts one family per paragraph. Reuse its block structure, but resolve mixed
    // inline text by run. Leave images and any non-round-tripping Markdown to its own renderer.
    private static let inline = TextMemo<AttributedString?>(limit: 256)

    static func paragraph(_ content: MarkdownContent) -> AttributedString? {
        guard FontScheme.current == .songti else { return nil }
        let plain = content.renderPlainText()
        let needsSerif = songti != nil && chinese.firstMatch(in: plain, range: NSRange(location: 0, length: plain.utf16.count)) != nil
        // MarkdownUI's native label is sufficient for ordinary Latin/code. Use the explicit
        // cascade for inline code containing symbols outside the bundled primary face.
        guard needsSerif || !plain.utf8.allSatisfy({ $0 < 128 }) else { return nil }
        let source = content.renderMarkdown()
        guard (needsSerif || source.contains("`")), !source.contains("![") else { return nil }
        let parsed = inline(source) { text in
            try? AttributedString(markdown: SingleTildeEscape.apply(text), options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace))
        }
        guard let parsed, String(parsed.characters).replacingOccurrences(of: "\n", with: " ") == plain.replacingOccurrences(of: "\n", with: " ") else { return nil }
        return parsed
    }
}

extension View {
    /// The app-wide font design overrides named families. Clear it only on the opted-in text.
    @ViewBuilder func readingFontDesign() -> some View {
        if FontScheme.current == .songti { self.fontDesign(nil) } else { self }
    }
}

/// MarkdownUI resolves named families through Font.custom at the run's existing scaled size.
nonisolated struct MarkdownCodeFamily: TextStyle {
    let name: String?

    func _collectAttributes(in attributes: inout AttributeContainer) {
        if let name {
            FontFamily(.custom(name))._collectAttributes(in: &attributes)
        } else {
            FontFamilyVariant(.monospaced)._collectAttributes(in: &attributes)
        }
    }
}

extension EnvironmentValues {
    @Entry var quietReading = false
    @Entry var quotedReading = false
    @Entry var syntaxHighlightedFile = false
}

/// Plain fences use the same rounded, body-relative size as MarkdownUI, with a real
/// Core Text cascade. File previews retain their own syntax highlighter and its colors.
struct ReadingCodeLabel: View {
    let config: CodeBlockConfiguration
    @Environment(\.syntaxHighlightedFile) private var highlighted
    @Environment(\.quietReading) private var quiet
    @ScaledMetric(relativeTo: .body) private var points = Theme.Level.body.size * Theme.Font.scale

    init(config: CodeBlockConfiguration) { self.config = config }

    var body: some View {
        if FontScheme.current == .songti, !highlighted {
            let scale = Theme.Level.code.size / Theme.Level.body.size
            let size = ReplyMetrics.points(scale, of: points * (quiet ? ReplyMetrics.quiet : 1))
            Text(verbatim: config.content).font(Font(ReadingFonts.codeFont(size: size) as CTFont))
        } else {
            config.label
        }
    }
}

struct ReadingParagraph: View {
    let config: BlockConfiguration
    let linkColor: Color

    init(config: BlockConfiguration, linkColor: Color = Theme.accent) {
        self.config = config
        self.linkColor = linkColor
    }
    @Environment(\.quietReading) private var quiet
    @Environment(\.quotedReading) private var quoted
    @ScaledMetric(relativeTo: .body) private var points = Theme.Level.body.size * Theme.Font.scale

    var body: some View {
        if let text = ReadingFonts.paragraph(config.content) {
            let size = (points * (quiet ? ReplyMetrics.quiet : 1)).rounded()
            Text(ReadingFonts.prose(text, size: size, linkColor: linkColor, codeInk: quiet || quoted ? nil : Theme.Reply.codeInk))
                .font(Font.system(size: size, design: StyleSpec.current.fontDesign))
                .foregroundColor(quiet || quoted ? .secondary : nil)
                .fontDesign(nil)
        } else {
            config.label
        }
    }
}
