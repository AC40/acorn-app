import SwiftUI

/// Renders chat markdown natively: headings, lists, code blocks with copy,
/// tables, quotes, links. Parsing is cached per text.
public struct MarkdownView: View {
    public var text: String
    public var font: Font
    public var color: Color
    /// Fill the available width (messages) or hug the text (bubbles).
    public var fills: Bool

    public init(_ text: String, font: Font = .acornMessage, color: Color = AcornColor.ink, fills: Bool = true) {
        self.text = text
        self.font = font
        self.color = color
        self.fills = fills
    }

    public var body: some View {
        let blocks = MarkdownCache.shared.blocks(for: text)
        VStack(alignment: .leading, spacing: 10) {
            #if os(macOS)
            if quoteSource != nil {
                ForEach(Array(MarkdownBlock.parts(blocks).enumerated()), id: \.offset) { _, part in
                    switch part {
                    case .prose(let blocks):
                        if MathText.mayContain(text), case let found = MarkdownBlock.formulas(in: blocks), !found.isEmpty {
                            WithFormulas(formulas: found, size: ProseBuilder.size(of: font), color: color) { prose(blocks, $0) }
                        } else {
                            prose(blocks, [:])
                        }
                    case .block(let block):
                        MarkdownBlockView(block: block, font: font, color: color)
                    }
                }
            } else {
                list(blocks)
            }
            #else
            list(blocks)
            #endif
        }
        .frame(maxWidth: fills ? .infinity : nil, alignment: .leading)
    }

    #if os(macOS)
    private func prose(_ blocks: [MarkdownBlock], _ drawings: [String: Drawing]) -> some View {
        ProseText(content: ProseContent(body: .blocks(blocks), size: ProseBuilder.size(of: font), color: color,
                                        tokens: tokens, links: links, marks: marks, markCurrent: markCurrent, drawings: drawings), fills: fills)
    }
    #endif

    private func list(_ blocks: [MarkdownBlock]) -> some View {
        ForEach(Array(blocks.enumerated()), id: \.offset) { _, block in
            MarkdownBlockView(block: block, font: font, color: color)
        }
    }

    // Text of a message is drawn by `ProseText`, which can quote a part of it.
    @Environment(\.quoteSource) private var quoteSource
    @Environment(\.messageTokens) private var tokens
    @Environment(\.textLinks) private var links
    @Environment(\.searchMarks) private var marks
    @Environment(\.searchMarkCurrent) private var markCurrent
}

@MainActor
final class MarkdownCache {
    static let shared = MarkdownCache()
    private var blocks: [String: [MarkdownBlock]] = [:]
    private var inline: [String: AttributedString] = [:]
    private var order: [String] = []

    func blocks(for text: String) -> [MarkdownBlock] {
        if let b = blocks[text] { return b }
        let b = MarkdownParser.parse(text)
        blocks[text] = b
        order.append(text)
        if order.count > 400 {
            let drop = order.prefix(100)
            for key in drop { blocks[key] = nil }
            order.removeFirst(100)
        }
        return b
    }

    func attributed(_ text: String) -> AttributedString {
        if let a = inline[text] { return a }
        let (words, formulas) = MathText.split(text)
        var a = (try? AttributedString(markdown: words, options: .init(allowsExtendedAttributes: true, interpretedSyntax: .inlineOnlyPreservingWhitespace,
                                                                         failurePolicy: .returnPartiallyParsedIfPossible))) ?? AttributedString(words)
        for run in a.runs {
            // Inline code is told apart by its face alone: no box, no
            // colour. The accent is kept for what can be clicked.
            if run.link != nil {
                a[run.range].foregroundColor = AcornColor.accent
                a[run.range].underlineStyle = .single
            }
        }
        if !formulas.isEmpty {
            var i = a.startIndex, n = 0
            while i < a.endIndex {
                let next = a.characters.index(after: i)
                if a.characters[i] == MathText.mark, n < formulas.count {
                    a[i..<next][FormulaAttribute.self] = formulas[n]
                    n += 1
                }
                i = next
            }
        }
        if inline.count > 2000 { inline.removeAll() }
        inline[text] = a
        return a
    }
}

struct MarkdownBlockView: View {
    var block: MarkdownBlock
    var font: Font
    var color: Color

    var body: some View {
        switch block {
        case .heading(let level, let text):
            InlineText(text, font: headingFont(level), color: color)
                .padding(.top, document ? (level <= 2 ? 6 : 2) : 6)
                .accessibilityAddTraits(.isHeader)
        case .paragraph(let text):
            if let line = LinkLine(text) {
                LinkLineView(line: line, font: font, color: color)
            } else {
                InlineText(text, font: font, color: color)
            }
        case .list(let ordered, let start, let items):
            VStack(alignment: .leading, spacing: 5) {
                ForEach(Array(items.enumerated()), id: \.offset) { idx, item in
                    HStack(alignment: .firstTextBaseline, spacing: 7) {
                        Group {
                            if let checked = item.checked {
                                Image(systemName: checked ? "checkmark.square.fill" : "square")
                                    .foregroundStyle(checked ? AcornColor.moss : AcornColor.inkTertiary)
                            } else if ordered {
                                Text("\(start + idx).").monospacedDigit().foregroundStyle(AcornColor.inkSecondary)
                            } else {
                                Circle().fill(AcornColor.inkTertiary).frame(width: 5, height: 5).alignmentGuide(.firstTextBaseline) { d in d.height + 1 }
                            }
                        }
                        .font(font)
                        .frame(minWidth: ordered ? 18 : 10, alignment: .trailing)
                        VStack(alignment: .leading, spacing: 6) {
                            ForEach(Array(item.blocks.enumerated()), id: \.offset) { _, b in
                                MarkdownBlockView(block: b, font: font, color: color)
                            }
                        }
                    }
                }
            }
        case .code(let language, let code, _) where language?.lowercased() == PageBlock.language && document && pageData != nil:
            PageBlockView(code: code)
        case .code(let language, let code, true) where language?.lowercased() == "mermaid" && draws:
            MermaidView(source: code)
        case .code(let language, let code, true) where language?.lowercased() == "chart" && draws && InlineChart(code) != nil:
            if let chart = InlineChart(code) { InlineChartView(chart: chart) }
        case .code(let language, let code, true) where HTMLResult.isOne(language) && draws:
            HTMLResultView(html: code)
        case .code(let language, let code, let closed):
            CodeBlockView(code: code, language: HTMLResult.isOne(language) ? "html" : language, previews: closed && draws)
        case .math(let tex):
            MathBlockView(tex: tex, font: font, color: color)
        case .quote(let blocks):
            if let command = MarkdownBlock.quotedCode(blocks) {
                // "> `command`": a command set apart, not a quotation.
                CodeBlockView(code: command, language: nil, wraps: true)
            } else {
                quote(blocks)
            }
        case .table(let header, let alignments, let rows):
            TableBox(header: header, alignments: alignments, rows: rows, font: font)
        case .rule:
            Rectangle().fill(AcornColor.hairline).frame(height: 1).padding(.vertical, 4)
        }
    }

    private func quote(_ blocks: [MarkdownBlock]) -> some View {
        HStack(alignment: .top, spacing: 10) {
            RoundedRectangle(cornerRadius: 1.5).fill(AcornColor.hairlineStrong).frame(width: 3)
            VStack(alignment: .leading, spacing: 8) {
                ForEach(Array(blocks.enumerated()), id: \.offset) { _, b in
                    MarkdownBlockView(block: b, font: font, color: AcornColor.inkSecondary)
                }
            }
        }
        .fixedSize(horizontal: false, vertical: true)
    }

    /// Fenced blocks become pictures in what a bot wrote, not in what the
    /// user sent or in a log.
    @Environment(\.drawsBlocks) private var draws
    @Environment(\.markdownDocument) private var document
    @Environment(\.pageData) private var pageData

    func headingFont(_ level: Int) -> Font {
        if document {
            switch level {
            case 1: return .acornDisplay(22)
            case 2: return .acornDisplay(18.5)
            case 3: return .system(size: 15.5, weight: .semibold)
            default: return .system(size: 14, weight: .semibold)
            }
        }
        // In a chat answer a heading only marks a part: a little larger
        // than the text, never a title.
        #if os(macOS)
        switch level {
        case 1: return .system(size: 17, weight: .semibold)
        case 2: return .system(size: 15.5, weight: .semibold)
        default: return .system(size: 14, weight: .semibold)
        }
        #else
        switch level {
        case 1: return .system(.title3, weight: .semibold)
        case 2: return .system(.headline).leading(.standard)
        default: return .system(.body, weight: .semibold)
        }
        #endif
    }
}

struct InlineText: View {
    var text: String
    var font: Font
    var color: Color
    init(_ text: String, font: Font, color: Color) {
        self.text = text
        self.font = font
        self.color = color
    }
    /// Mentions, skills and a leading command in a user's message.
    @Environment(\.messageTokens) private var tokens
    /// Bots and files named in a bot's message.
    @Environment(\.textLinks) private var links
    /// Words of a find in the thread.
    @Environment(\.searchMarks) private var marks
    @Environment(\.searchMarkCurrent) private var markCurrent

    var body: some View {
        let parsed = links.apply(to: MarkdownCache.shared.attributed(text))
        let marked = tokens.map { $0.highlight(parsed, font: font) } ?? parsed
        let base = marks.map { SearchMarks.apply($0, to: marked, current: markCurrent) } ?? marked
        if MathText.mayContain(text), case let found = base.formulas, !found.isEmpty {
            WithFormulas(formulas: found, size: MathStyle.size(of: font), color: color) { styled(base.text(with: $0)) }
        } else {
            styled(Text(base))
        }
    }

    private func styled(_ text: Text) -> some View {
        text
            .font(font)
            .foregroundStyle(color)
            .lineSpacing(3)
            .tint(AcornColor.accent)
            .fixedSize(horizontal: false, vertical: true)
            .selectableText()
            .modifier(hit)
    }

    /// The line of the match, by how much of the text is before it.
    private var hit: MarksHit {
        guard markCurrent, let best = marks?.best(in: self.text) else { return MarksHit(score: nil) { _ in 0 } }
        let part = CGFloat(self.text.distance(from: self.text.startIndex, to: best.range.lowerBound)) / CGFloat(max(self.text.count, 1))
        return MarksHit(score: best.score) { part * $0.height }
    }
}

/// A code block with language label, copy button and light highlighting.
public struct CodeBlockView: View {
    public var code: String
    public var language: String?
    public var label: String?
    public var maxHeight: CGFloat?
    public var wraps: Bool
    /// HTML can be looked at.
    var previews = false
    @State private var showsPreview = false
    @State private var copied = false
    @State private var viewport: CGFloat = 0

    /// - language: enables highlighting and is the default label.
    /// - label: header text; nil shows the language (or nothing).
    /// - maxHeight: long blocks scroll inside this height; short ones fit their text.
    /// - wraps: wrap long lines instead of scrolling sideways (for prose like mail previews).
    public init(code: String, language: String?, label: String? = nil, maxHeight: CGFloat? = nil, wraps: Bool = false) {
        self.init(code: code, language: language, label: label, maxHeight: maxHeight, wraps: wraps, previews: false)
    }

    init(code: String, language: String?, label: String? = nil, maxHeight: CGFloat? = nil, wraps: Bool = false, previews: Bool) {
        self.previews = previews && language?.lowercased() == "html"
        self.code = code
        self.language = language
        self.label = label
        self.maxHeight = maxHeight
        self.wraps = wraps
    }

    private var lineCount: Int { code.reduce(1) { $1 == "\n" ? $0 + 1 : $0 } }
    private var isTall: Bool {
        guard let maxHeight else { return false }
        return CGFloat(lineCount) * 19 + 12 > maxHeight || (wraps && code.count > Int(maxHeight) * 2)
    }

    private var styled: AttributedString {
        if let language, !language.isEmpty { return CodeHighlighter.highlight(code, language: language) }
        return AttributedString(code)
    }

    private var title: String? { label ?? language?.lowercased() }

    private func copyButton(iconOnly: Bool) -> some View {
        Button {
            Clipboard.copy(code)
            Haptics.success()
            withAnimation(Motion.quick) { copied = true }
            Task { try? await Task.sleep(for: .seconds(1.6)); withAnimation(Motion.quick) { copied = false } }
        } label: {
            Label(copied ? "Copied" : "Copy", systemImage: copied ? "checkmark" : "doc.on.doc")
                .labelStyle(CopyLabelStyle(iconOnly: iconOnly))
                .font(iconOnly ? .system(size: 11.5, weight: .medium) : .acornMicro)
                .foregroundStyle(copied ? AcornColor.moss : AcornColor.inkSecondary)
                .contentTransition(.symbolEffect(.replace))
        }
        .buttonStyle(.plain)
        .help("Copy")
        .accessibilityLabel(copied ? "Copied" : "Copy code")
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if let title {
                HStack {
                    Text(title).font(.acornMicro).foregroundStyle(AcornColor.inkSecondary)
                    Spacer()
                    if previews {
                        Button { showsPreview = true } label: { Label("Preview", systemImage: "eye").labelStyle(CopyLabelStyle(iconOnly: false)) }
                            .buttonStyle(.plain).font(.acornMicro).foregroundStyle(AcornColor.inkSecondary).padding(.trailing, 8)
                            .sheet(isPresented: $showsPreview) { HTMLSheet(html: code) }
                    }
                    copyButton(iconOnly: false)
                }
                .padding(.horizontal, 12).padding(.top, 8).padding(.bottom, 6)
            }
            if isTall, let maxHeight {
                // A view that scrolls both ways centres text narrower than
                // itself; the minimum width keeps short code at the left edge.
                ScrollView(wraps ? [.vertical] : [.vertical, .horizontal], showsIndicators: true) {
                    codeText.frame(minWidth: wraps ? nil : viewport, alignment: .leading)
                }
                .frame(height: maxHeight)
                .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { viewport = $0 }
            } else if wraps {
                codeText
            } else {
                ScrollView(.horizontal, showsIndicators: false) { codeText }
            }
        }
        // No title: no header row; the copy button sits in the corner.
        .padding(.top, title == nil ? 10 : 0)
        .overlay(alignment: .topTrailing) {
            if title == nil {
                copyButton(iconOnly: true).frame(width: 26, height: 24).contentShape(Rectangle()).padding(.top, 5).padding(.trailing, 5)
            }
        }
        .acornSurface(AcornColor.sunken, radius: Radius.m)
    }

    @Environment(\.quoteSource) private var quoteSource

    @ViewBuilder private var codeBody: some View {
        #if os(macOS)
        if quoteSource != nil {
            ProseText(content: ProseContent(body: .code(code, language: language)), fills: wraps)
        } else {
            Text(styled).font(.acornMono).lineSpacing(2.5).selectableText()
        }
        #else
        Text(styled).font(.acornMono).lineSpacing(2.5).selectableText()
        #endif
    }

    private var codeText: some View {
        codeBody
            .fixedSize(horizontal: !wraps, vertical: true)
            .frame(maxWidth: wraps ? .infinity : nil, alignment: .leading)
            .padding(.leading, 12).padding(.trailing, title == nil ? 36 : 12).padding(.bottom, 10)
    }
}

struct MarkdownTableView: View {
    var header: [String]
    var alignments: [MarkdownAlignment]
    var rows: [[String]]
    var font: Font
    /// Not Markdown and not scrolled: values of a page's table, for a PDF.
    var plain = false
    var scrolls = true
    var cellWidth: CGFloat = 320
    @Environment(\.textLinks) private var links

    var body: some View {
        if plain { grid } else if !scrolls { grid.fixedSize() } else { ScrollView(.horizontal, showsIndicators: false) { grid.fixedSize() } }
    }

    private var grid: some View {
            Grid(alignment: .leading, horizontalSpacing: 0, verticalSpacing: 0) {
                GridRow {
                    ForEach(Array(header.enumerated()), id: \.offset) { i, cell in
                        cellView(cell, i, bold: true).modifier(shade(AcornColor.sunken, i))
                    }
                }
                ForEach(Array(rows.enumerated()), id: \.offset) { r, row in
                    Divider().overlay(AcornColor.hairline).gridCellUnsizedAxes(.horizontal)
                    GridRow {
                        ForEach(Array(row.enumerated()), id: \.offset) { i, cell in
                            cellView(cell, i, bold: false).modifier(shade(r % 2 == 1 ? AcornColor.sunken.opacity(0.35) : .clear, i))
                        }
                    }
                }
            }
            .acornClipped(radius: Radius.m)
    }

    private func shade(_ color: Color, _ col: Int) -> CellShade {
        let a = col < alignments.count ? alignments[col] : .leading
        return CellShade(color: color, alignment: a == .trailing ? .trailing : a == .center ? .center : .leading)
    }

    func cellView(_ text: String, _ col: Int, bold: Bool) -> some View {
        let a = col < alignments.count ? alignments[col] : .leading
        return CellWidth(most: plain ? cellWidth : textScaled(cellWidth)) {
            if plain {
                Text(verbatim: text)
            } else if case let words = links.apply(to: MarkdownCache.shared.attributed(text)), case let found = MathText.mayContain(text) ? words.formulas : [], !found.isEmpty {
                WithFormulas(formulas: found, size: MathStyle.size(of: font), color: AcornColor.ink) { words.text(with: $0) }
            } else {
                Text(links.apply(to: MarkdownCache.shared.attributed(text)))
            }
        }
            .font(bold ? font.weight(.semibold) : font)
            .foregroundStyle(AcornColor.ink)
            .multilineTextAlignment(a == .trailing ? .trailing : a == .center ? .center : .leading)
            .frame(minWidth: textScaled(60), maxWidth: plain ? cellWidth : nil, alignment: a == .trailing ? .trailing : a == .center ? .center : .leading)
            .padding(.horizontal, 10).padding(.vertical, 6)
            .gridColumnAlignment(a == .trailing ? .trailing : a == .center ? .center : .leading)
            .selectableText()
    }
}

/// As wide as its words, up to a limit; then it is as high as the wrapped text.
/// (`frame(maxWidth:)` in a grid that measures freely keeps the height of one line.)
private struct CellWidth: Layout {
    var most: CGFloat

    private func size(_ s: LayoutSubview, _ proposal: ProposedViewSize) -> CGSize {
        let own = s.sizeThatFits(.unspecified)
        let room = min(most, max(proposal.width ?? most, 1))
        return own.width <= room ? own : s.sizeThatFits(ProposedViewSize(width: room, height: nil))
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        subviews.first.map { size($0, proposal) } ?? .zero
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        subviews.first?.place(at: bounds.origin, proposal: ProposedViewSize(bounds.size))
    }
}

/// The shading of a row reaches over the whole cell, also beside a taller or
/// wider one.
private struct CellShade: ViewModifier {
    var color: Color
    var alignment: Alignment
    func body(content: Content) -> some View {
        content.frame(maxWidth: .infinity, maxHeight: .infinity, alignment: alignment).background(color)
    }
}

/// Light, fast syntax coloring: comments, strings, numbers and keywords.
enum CodeHighlighter {
    static let keywords: Set<String> = [
        "func", "let", "var", "if", "else", "for", "while", "return", "import", "struct", "class", "enum", "case", "switch", "guard", "in",
        "def", "from", "as", "with", "try", "catch", "throw", "throws", "async", "await", "const", "function", "type", "interface", "export",
        "public", "private", "static", "package", "go", "defer", "range", "nil", "null", "true", "false", "None", "True", "False", "self", "this",
        "new", "do", "fn", "pub", "use", "mut", "impl", "match", "elif", "not", "and", "or", "echo", "then", "fi", "done", "select", "where",
    ]

    static func highlight(_ code: String, language: String?) -> AttributedString {
        var out = AttributedString()
        let hashComments = ["python", "py", "sh", "bash", "zsh", "shell", "ruby", "rb", "yaml", "yml", "toml", "r"].contains(language?.lowercased() ?? "")
        let chars = Array(code)
        var i = 0
        func append(_ s: String, _ color: Color?) {
            var a = AttributedString(s)
            if let color { a.foregroundColor = color }
            out.append(a)
        }
        let comment = AcornColor.inkTertiary, string = AcornColor.moss, number = AcornColor.plum
        while i < chars.count {
            let c = chars[i]
            // Comments.
            // In a shell "//" is part of an address or path, and "#" starts a
            // comment only at the start of a word.
            if (c == "/" && !hashComments && i + 1 < chars.count && chars[i + 1] == "/") || (c == "#" && hashComments && (i == 0 || chars[i - 1].isWhitespace)) || (c == "-" && i + 1 < chars.count && chars[i + 1] == "-" && language == "sql") {
                var j = i
                while j < chars.count && chars[j] != "\n" { j += 1 }
                append(String(chars[i..<j]), comment)
                i = j
                continue
            }
            // Strings.
            if c == "\"" || c == "'" || c == "`" {
                var j = i + 1
                while j < chars.count && chars[j] != c && chars[j] != "\n" {
                    if chars[j] == "\\" { j += 1 }
                    j += 1
                }
                j = min(j + 1, chars.count)
                append(String(chars[i..<j]), string)
                i = j
                continue
            }
            // Numbers.
            if c.isNumber && (i == 0 || !(chars[i - 1].isLetter || chars[i - 1] == "_")) {
                var j = i
                while j < chars.count && (chars[j].isNumber || chars[j] == "." || chars[j] == "_" || chars[j] == "x") { j += 1 }
                append(String(chars[i..<j]), number)
                i = j
                continue
            }
            // Words.
            if c.isLetter || c == "_" {
                var j = i
                while j < chars.count && (chars[j].isLetter || chars[j].isNumber || chars[j] == "_") { j += 1 }
                let word = String(chars[i..<j])
                if keywords.contains(word) {
                    // Keywords stand out by weight; colour is for strings and numbers.
                    var a = AttributedString(word)
                    a.font = .acornMono.weight(.semibold)
                    out.append(a)
                } else {
                    append(word, nil)
                }
                i = j
                continue
            }
            var j = i
            while j < chars.count {
                let d = chars[j]
                if d.isLetter || d.isNumber || d == "_" || d == "\"" || d == "'" || d == "`" || d == "/" || d == "#" || d == "-" { break }
                j += 1
            }
            if j == i { j = i + 1 }
            append(String(chars[i..<j]), nil)
            i = j
        }
        return out
    }
}

extension EnvironmentValues {
    /// Markdown shown as a document (pages, skills): full-size headings.
    /// Off in chat, where headings stay close to the text size.
    @Entry var markdownDocument = false
    /// Mermaid, charts and HTML results are drawn.
    @Entry var drawsBlocks = false
}

extension AttributedString {
    var formulas: [MathText.Formula] { runs.compactMap { $0[FormulaAttribute.self] } }

    /// Words with the drawn formulas between them.
    func text(with drawings: [String: Drawing]) -> Text {
        var out = Text(verbatim: ""), rest = startIndex
        for run in runs {
            guard let f = run[FormulaAttribute.self] else { continue }
            if rest < run.range.lowerBound { out = Text("\(out)\(Text(AttributedString(self[rest..<run.range.lowerBound])))") }
            if let d = drawings[f.tex] {
                out = Text("\(out)\(Text(d.picture).baselineOffset(-d.depth).accessibilityLabel(Text(verbatim: f.tex)))")
            } else {
                out = Text("\(out)\(Text(verbatim: MathText.readable(f)))")
            }
            rest = run.range.upperBound
        }
        if rest < endIndex { out = Text("\(out)\(Text(AttributedString(self[rest...])))") }
        return out
    }

    /// The words, formulas as they were written.
    var plainWithFormulas: String {
        runs.map { $0[FormulaAttribute.self]?.source ?? String(self[$0.range].characters) }.joined()
    }
}

extension MarkdownBlock {
    static func formulas(in blocks: [MarkdownBlock]) -> [MathText.Formula] {
        blocks.flatMap { b -> [MathText.Formula] in
            switch b {
            case .heading(_, let t), .paragraph(let t): MathText.split(t).formulas
            case .list(_, _, let items): items.flatMap { formulas(in: $0.blocks) }
            case .quote(let inner): formulas(in: inner)
            case .code, .table, .rule, .math: []
            }
        }
    }

    /// The command of a quote that holds nothing but one inline code span
    /// ("> `git log`"), nil for any other quote.
    static func quotedCode(_ blocks: [MarkdownBlock]) -> String? {
        guard blocks.count == 1, case .paragraph(let p) = blocks[0] else { return nil }
        let t = p.trimmingCharacters(in: .whitespacesAndNewlines)
        guard t.count > 2, t.first == "`", t.last == "`" else { return nil }
        let inner = t.dropFirst().dropLast()
        guard !inner.contains("`"), !inner.trimmingCharacters(in: .whitespaces).isEmpty else { return nil }
        return String(inner).replacingOccurrences(of: "\n", with: " ")
    }
}

/// A paragraph that is one web address, maybe after a short lead such as
/// an emoji: shown as one line, not a raw address broken over lines.
nonisolated struct LinkLine: Equatable {
    var lead: String
    var url: URL

    init?(_ text: String) {
        let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard t.count < 2000, !t.contains("\n") else { return nil }
        var lead = ""
        var rest = Substring(t)
        if let space = t.firstIndex(of: " ") {
            let head = t[..<space]
            // A lead of a few symbols ("👉", "→", "-"), never words.
            guard head.count <= 3, !head.contains(where: { $0.isLetter || $0.isNumber }) else { return nil }
            lead = String(head)
            rest = t[t.index(after: space)...].drop(while: { $0 == " " })
        }
        var address = String(rest)
        if address.hasPrefix("<"), address.hasSuffix(">") {
            address = String(address.dropFirst().dropLast())
        } else if address.hasPrefix("["), let mid = address.range(of: "]("), address.hasSuffix(")") {
            let label = String(address[address.index(after: address.startIndex)..<mid.lowerBound])
            let target = String(address[mid.upperBound..<address.index(before: address.endIndex)])
            // Only a link that shows its own address; a named link reads fine inline.
            guard label == target || label.trimmingCharacters(in: CharacterSet(charactersIn: "<>")) == target else { return nil }
            address = target
        }
        guard address.hasPrefix("http://") || address.hasPrefix("https://"), !address.contains(" "),
              let url = URL(string: address), let host = url.host(), !host.isEmpty else { return nil }
        self.lead = lead
        self.url = url
    }

    var host: String {
        let h = url.host() ?? ""
        return h.hasPrefix("www.") ? String(h.dropFirst(4)) : h
    }

    /// The rest of the address, decoded, for a grey tail that may be cut.
    var tail: String {
        var p = url.path(percentEncoded: false)
        if let q = url.query(percentEncoded: true), !q.isEmpty { p += "?" + (q.removingPercentEncoding ?? q) }
        return p == "/" ? "" : p
    }
}

struct LinkLineView: View {
    var line: LinkLine
    var font: Font
    var color: Color
    @Environment(\.openURL) private var openURL
    @Environment(\.linkPreviews) private var previews
    @Environment(AcornStore.self) private var store: AcornStore?

    /// The page's own title, once the server has read it. The line keeps its
    /// height, so nothing moves when it arrives.
    private var shown: LinkPreviews.Shown? {
        guard previews, let store else { return nil }
        return LinkPreviews.shared.shown(line.url, api: store.api)
    }

    var body: some View {
        let shown = shown
        HStack(spacing: 8) {
            if !line.lead.isEmpty {
                Text(line.lead).font(font).foregroundStyle(color)
            }
            Button { openURL(line.url) } label: {
                HStack(spacing: 6) {
                    if let icon = shown?.icon {
                        icon.resizable().aspectRatio(contentMode: .fit).frame(width: 15, height: 15).clipShape(RoundedRectangle(cornerRadius: Radius.xs, style: .continuous))
                    } else {
                        Image(systemName: "arrow.up.right.square").font(.system(size: 11.5, weight: .semibold))
                    }
                    if let shown {
                        Text(shown.title).fontWeight(.medium)
                        Text(line.host).foregroundStyle(AcornColor.inkSecondary).layoutPriority(1)
                    } else {
                        Text(line.host).fontWeight(.medium).layoutPriority(1)
                        if !line.tail.isEmpty {
                            Text(line.tail).foregroundStyle(AcornColor.inkSecondary).truncationMode(.middle)
                        }
                    }
                }
                .font(.acornCallout)
                .lineLimit(1)
                .foregroundStyle(AcornColor.accent)
                .padding(.horizontal, 10)
                #if os(macOS)
                .frame(height: textScaled(28))
                #else
                .frame(minHeight: textScaled(34))
                #endif
                .background(AcornColor.accentSoft.opacity(0.8), in: RoundedRectangle(cornerRadius: Radius.m, style: .continuous))
                .contentShape(RoundedRectangle(cornerRadius: Radius.m, style: .continuous))
            }
            .buttonStyle(.plain)
            .help(line.url.absoluteString)
            .contextMenu {
                Button("Open Link", systemImage: "arrow.up.right.square") { openURL(line.url) }
                Button("Copy Link", systemImage: "link") { Clipboard.copy(line.url.absoluteString) }
            }
            .accessibilityLabel(shown.map { "Link: \($0.title), \(line.host)" } ?? "Link: \(line.host)")
            .accessibilityHint(line.url.absoluteString)
        }
        .frame(maxWidth: textScaled(560), alignment: .leading)
        .animation(Motion.fade, value: shown)
        .task(id: previews) {
            // A moment on screen first: a quick scroll past asks for nothing.
            guard previews, let store, (try? await Task.sleep(for: .milliseconds(250))) != nil else { return }
            await LinkPreviews.shared.load(line.url, api: store.api)
        }
    }
}

private struct CopyLabelStyle: LabelStyle {
    var iconOnly: Bool
    func makeBody(configuration: Configuration) -> some View {
        if iconOnly {
            configuration.icon
        } else {
            HStack(spacing: 4) { configuration.icon; configuration.title }
        }
    }
}
