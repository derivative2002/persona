package persona.core.designsystem

import androidx.compose.runtime.Composable
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.remember
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.font.FontFamily
import com.mikepenz.markdown.model.MarkdownAnnotator
import com.mikepenz.markdown.model.markdownAnnotator
import com.mikepenz.markdown.utils.getUnescapedTextInNode
import org.intellij.markdown.MarkdownElementTypes
import org.intellij.markdown.MarkdownTokenTypes
import org.intellij.markdown.flavours.gfm.GFMTokenTypes

enum class FontScheme { Default, Songti }

internal val LocalFontScheme = compositionLocalOf { FontScheme.Default }

// AnnotatedString uses UTF-16 offsets, as do Matcher and the Markdown renderer. Only override
// the family: links, emphasis, sizes and the style's Latin face are all still the caller's.
private val chinese = Regex("[\\p{IsHan}\\u3000-\\u303F\\uFF01-\\uFF60]+")
private val serif = SpanStyle(fontFamily = FontFamily.Serif)

internal fun AnnotatedString.withChineseSerif(): AnnotatedString {
    val matches = chinese.findAll(text).iterator()
    if (!matches.hasNext()) return this
    val result = AnnotatedString.Builder(this)
    for (match in matches) result.addStyle(serif, match.range.first, match.range.last + 1)
    return result.toAnnotatedString()
}

@Composable
fun readingText(text: AnnotatedString, scheme: FontScheme = PersonaTheme.fontScheme): AnnotatedString =
    if (scheme == FontScheme.Default) text else remember(text) { text.withChineseSerif() }

/** Decorate only prose leaves, never Markdown syntax, headings, card titles or code spans. */
@Composable
fun readingAnnotator(base: MarkdownAnnotator = markdownAnnotator()): MarkdownAnnotator {
    if (PersonaTheme.fontScheme == FontScheme.Default) return base
    return remember(base) { chineseProse(base) }
}

internal fun chineseProse(base: MarkdownAnnotator) =
    markdownAnnotator(base.config) { content, child ->
        if (base.annotate?.invoke(this, content, child) == true) return@markdownAnnotator true
        if (child.type != MarkdownTokenTypes.TEXT) return@markdownAnnotator false
        val block = generateSequence(child.parent) { it.parent }.firstOrNull {
            it.type == MarkdownElementTypes.PARAGRAPH || it.type == GFMTokenTypes.CELL ||
                it.type == MarkdownElementTypes.CODE_SPAN
        }
        if (block == null || block.type == MarkdownElementTypes.CODE_SPAN) return@markdownAnnotator false
        val start = length
        val words = child.getUnescapedTextInNode(content)
        append(words)
        for (match in chinese.findAll(words)) addStyle(serif, start + match.range.first, start + match.range.last + 1)
        true
    }
