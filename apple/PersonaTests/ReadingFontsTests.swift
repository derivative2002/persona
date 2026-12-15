import MarkdownUI
import SwiftUI
import Testing
import UIKit
@testable import Persona

@MainActor
struct ReadingFontsTests {
    @Test func defaultAndResetLeaveTextAndTheCodeLevelAlone() throws {
        let original = FontScheme.current
        defer { FontScheme.current = original }
        let text = AttributedString("English 中文")
        FontScheme.current = .standard
        #expect(ReadingFonts.prose(text) == text)
        #expect(ReadingFonts.code == Theme.Font.code)
        #expect(ReadingFonts.paragraph(MarkdownContent("中文")) == nil)
        let cache = PerTextScale { FontScheme.current }
        #expect(cache.value == .standard)
        FontScheme.current = .songti
        #expect(cache.value == .songti)
        let font = ReadingFonts.codeFont(size: Theme.Level.code.size)
        #expect(font.familyName == "Google Sans Code")
        #expect(font.pointSize == Theme.Level.code.size)
        #expect(ReadingFonts.codeName == font.fontName)
        let cascade = font.fontDescriptor.object(forKey: .cascadeList) as? [UIFontDescriptor]
        #expect(cascade?.first?.postscriptName == "JetBrainsMono-Regular")
        FontScheme.current = .standard
        #expect(cache.value == .standard)
        #expect(ReadingFonts.codeName == nil)
    }

    @Test func mixedRunsKeepTheLatinFaceLinksAndText() throws {
        let original = FontScheme.current
        defer { FontScheme.current = original }
        FontScheme.current = .songti
        let input = try AttributedString(markdown: "[English 中文](https://example.com) `run()`",
                                         options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace))
        let styled = ReadingFonts.prose(input, size: Theme.Level.body.size)
        #expect(String(styled.characters) == String(input.characters))
        let latin = try #require(styled.range(of: "English"))
        let han = try #require(styled.range(of: "中文"))
        let code = try #require(styled.range(of: "run()"))
        #expect(styled[latin].swiftUI.font == nil)
        #expect(styled[han].link == input[han].link)
        #expect(styled[code].swiftUI.font != nil)
        let available = UIFont(name: "Songti SC", size: Theme.Level.body.size)
            ?? UIFont(name: "STSongti-SC-Regular", size: Theme.Level.body.size)
        #expect((styled[han].swiftUI.font != nil) == (available != nil))
    }
}
