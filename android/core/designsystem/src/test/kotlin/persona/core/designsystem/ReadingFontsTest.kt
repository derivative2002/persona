package persona.core.designsystem

import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextLinkStyles
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import com.mikepenz.markdown.annotator.DefaultAnnotatorSettings
import com.mikepenz.markdown.annotator.buildMarkdownAnnotatedString
import com.mikepenz.markdown.model.State
import com.mikepenz.markdown.model.markdownAnnotator
import com.mikepenz.markdown.model.parseMarkdown
import org.junit.Assert.assertEquals
import org.junit.Assert.assertSame
import org.junit.Test

class ReadingFontsTest {
    @Test fun onlyChineseRunsChangeAndOffsetsStayInUtf16() {
        val original = buildAnnotatedString {
            append("A中文，B𠀀!")
            addStyle(SpanStyle(fontWeight = FontWeight.Bold), 0, length)
        }
        val result = original.withChineseSerif()
        assertEquals(original.text, result.text)
        assertEquals(original.spanStyles.first(), result.spanStyles.first())
        val serif = result.spanStyles.filter { it.item.fontFamily == FontFamily.Serif }
        assertEquals(listOf(1 to 4, 5 to 7), serif.map { it.start to it.end })
        val latin = AnnotatedString("Only English 123")
        assertSame(latin, latin.withChineseSerif())
    }

    @Test fun markdownLeavesCodeAndHeadingsOutOfChineseProse() {
        val text = "## 标题\n\n正文 Email **强调** `代码`"
        val root = (parseMarkdown(text) as State.Success).node
        val settings = DefaultAnnotatorSettings(
            linkTextSpanStyle = TextLinkStyles(),
            codeSpanStyle = SpanStyle(fontFamily = PersonaFonts.mono),
            annotator = chineseProse(markdownAnnotator()),
            highlightSpanStyle = SpanStyle(),
        )
        val rendered = text.buildMarkdownAnnotatedString(root, TextStyle.Default, settings)
        fun words(family: FontFamily) = rendered.spanStyles.filter { it.item.fontFamily == family }
            .map { rendered.text.substring(it.start, it.end).trim() }
        assertEquals(listOf("正文", "强调"), words(FontFamily.Serif))
        assertEquals(listOf("代码"), words(PersonaFonts.mono))
    }

    @Test fun onlyTheCodeFamiliesChangeInEveryStyle() {
        for (style in AppStyle.entries) {
            val before = Types.of(style)
            val changed = before.withCodeFamily(PersonaFonts.mono)
            assertEquals(PersonaFonts.mono, changed.code.fontFamily)
            assertEquals(PersonaFonts.mono, changed.codeSmall.fontFamily)
            assertEquals(before, changed.copy(code = changed.code.copy(fontFamily = before.code.fontFamily),
                codeSmall = changed.codeSmall.copy(fontFamily = before.codeSmall.fontFamily)))
        }
    }
}
