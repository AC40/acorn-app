import AcornBlob
import SwiftUI

/// The message a text on screen belongs to. Set by `MessageChrome`; text that
/// has one can be quoted in part.
struct QuoteSource: Equatable {
    var itemId: String
    var seq: Int
    var author: Author

    init(_ item: Item) {
        itemId = item.id
        seq = item.seq
        author = item.author
    }
}

/// Text the user selected in a message.
struct TextPick: Equatable {
    var source: QuoteSource
    var text: String
    /// Where it is, in the message's own space (`TextPick.space`).
    var rect: CGRect
    /// Where the pointer let go, for the bar's place.
    var x: CGFloat

    static let space = "message"
}

extension EnvironmentValues {
    @Entry var quoteSource: QuoteSource? = nil
    /// The text of a message on the Mac: one text view, to select across
    /// paragraphs. Also while the message is on its way and cannot be quoted
    /// yet: its text would be built a second time when the server has it.
    @Entry var isMessageText = false
    /// Text can be selected where it stands. Off in a message on the phone:
    /// a long press there opens the message's menu for the whole message,
    /// and "Select Text…" in it selects parts.
    @Entry var selectsTextInPlace = true
}

/// `.textSelection(.enabled)`, unless the text is in a message on the phone.
struct InPlaceSelection: ViewModifier {
    @Environment(\.selectsTextInPlace) private var on

    func body(content: Content) -> some View {
        if on { content.textSelection(.enabled) } else { content.textSelection(.disabled) }
    }
}

extension View {
    func selectableText() -> some View { modifier(InPlaceSelection()) }
}

extension MarkdownBlock {
    /// Running text: it can share one text view with its neighbours, so that
    /// a selection goes from one paragraph or list item into the next. Code,
    /// tables, rules and links on their own line have views of their own.
    var isProse: Bool {
        switch self {
        case .heading: true
        case .paragraph: true
        case .list(_, _, let items): items.allSatisfy { $0.blocks.allSatisfy(\.isProse) }
        case .quote(let blocks): blocks.allSatisfy(\.isProse)
        case .link, .code, .command, .mermaid, .chart, .html, .pageBlock, .table, .rule, .math: false
        }
    }

    enum Part: Equatable {
        case prose([MarkdownBlock])
        case block(MarkdownBlock)
    }

    /// The blocks with neighbouring prose joined.
    static func parts(_ blocks: [MarkdownBlock]) -> [Part] {
        var out: [Part] = []
        for b in blocks {
            guard b.isProse else { out.append(.block(b)); continue }
            if case .prose(let before) = out.last {
                out[out.count - 1] = .prose(before + [b])
            } else {
                out.append(.prose([b]))
            }
        }
        return out
    }
}

#if os(macOS)
import AcornKit
import AppKit

/// What a `ProseText` shows. Compared to decide whether to lay out again.
struct ProseContent: Hashable {
    enum Body: Hashable {
        case blocks([MarkdownBlock])
        case code(String, language: String?)
    }
    var body: Body
    var size: CGFloat = MacPoints.message
    var color: Color = AcornColor.ink
    var tokens: MessageTokens?
    var links = TextLinks()
    var marks: SearchQuery?
    var markCurrent = false
    /// Formulas by their LaTeX, as far as they are drawn.
    var drawings: [String: Drawing] = [:]

    /// The words tell texts apart; the rest is compared.
    func hash(into hasher: inout Hasher) {
        hasher.combine(body)
        hasher.combine(size)
    }
}

/// A text as AppKit shows it, with the sizes it had. A chat that is opened
/// again builds new views for the same messages: they find it here, and only
/// what is drawn is set in lines once more.
@MainActor final class ProseMade {
    let text: NSAttributedString
    fileprivate var sizes: [CGFloat: CGSize] = [:]

    private init(_ text: NSAttributedString) { self.text = text }

    private struct Key: Hashable { var content: ProseContent; var theme: AcornTheme; var scale: CGFloat }
    private static var made = RecentCache<Key, ProseMade>(sure: 300)

    /// `before`: what the same view showed until now. A text that is being
    /// written is a new one with each word, and nobody opens the shorter ones again.
    static func of(_ content: ProseContent, after before: ProseContent? = nil) -> ProseMade {
        let key = key(content)
        if let done = made[key] { return done }
        let done = ProseMade(ProseBuilder.build(content))
        if let before, let shorter = made[self.key(before)]?.text, shorter.length < done.text.length, done.text.string.hasPrefix(shorter.string) {
            made[self.key(before)] = nil
        }
        made[key] = done
        return done
    }

    private static func key(_ content: ProseContent) -> Key { Key(content: content, theme: .current, scale: TextScale.points(100)) }
}

/// The running text of a message on the Mac, in one AppKit text view. A
/// SwiftUI `Text` ends a selection at its own edge and tells nobody what is
/// selected; this one selects across paragraphs and list items and reports it.
struct ProseText: View {
    var content: ProseContent
    /// Fill the width (messages) or hug the text (bubbles).
    var fills = true

    @Environment(\.quoteSource) private var source
    @Environment(ThreadFocus.self) private var focus: ThreadFocus?
    @Environment(\.workBotId) private var filesOwner
    @State private var origin = CGPoint.zero

    var body: some View {
        ProseRepresentable(content: content, fills: fills, source: source) { view, pick in
            guard let focus, let source else { return }
            if let pick {
                focus.pick(TextPick(source: source, text: pick.text, rect: pick.rect.offsetBy(dx: origin.x, dy: origin.y), x: pick.x + origin.x), in: view)
            } else {
                focus.dropPick(of: view)
            }
        } onQuote: {
            focus?.quotePick()
        } onLink: {
            focus?.opener.open($0, of: filesOwner ?? "") ?? false
        } keeps: {
            focus?.pickBarFrame.contains($0) ?? false
        }
        .alignmentGuide(.firstTextBaseline) { _ in NSFont.systemFont(ofSize: content.size).ascender }
        .onGeometryChange(for: CGPoint.self) { $0.frame(in: .named(TextPick.space)).origin } action: { origin = $0 }
        .modifier(hit)
        // A heading's own space above it; the text view has none before its first line.
        .padding(.top, startsWithHeading ? MarkdownMetrics.aboveHeading : 0)
    }

    private var hit: MarksHit {
        guard content.markCurrent, let marks = content.marks else { return MarksHit(score: nil) { _ in 0 } }
        let text = ProseMade.of(content).text.string
        guard let best = marks.best(in: text) else { return MarksHit(score: nil) { _ in 0 } }
        let content = content
        return MarksHit(score: best.score) { ProseTextView.top(of: NSRange(best.range, in: text), in: content, width: $0.width) }
    }

    private var startsWithHeading: Bool {
        if case .blocks(let blocks) = content.body, case .heading = blocks.first { return true }
        return false
    }
}

private struct ProseRepresentable: NSViewRepresentable {
    var content: ProseContent
    var fills: Bool
    var source: QuoteSource?
    var onPick: (ProseTextView, ProseTextView.Pick?) -> Void
    var onQuote: () -> Void
    var onLink: (URL) -> Bool
    /// True for a point of the window where a click keeps the selection (the bar).
    var keeps: (CGPoint) -> Bool

    func makeNSView(context: Context) -> ProseTextView { ProseTextView() }

    func updateNSView(_ view: ProseTextView, context: Context) {
        view.source = source
        view.onPick = onPick
        view.onQuote = onQuote
        view.onLink = onLink
        view.keeps = keeps
        view.show(content)
    }

    func sizeThatFits(_ proposal: ProposedViewSize, nsView view: ProseTextView, context: Context) -> CGSize? {
        // The view may be asked for its size before its first update.
        view.show(content)
        let width = proposal.width.map { $0.isFinite ? max($0, 24) : ProseTextView.unlimited } ?? ProseTextView.unlimited
        let used = view.size(width: width)
        return CGSize(width: fills && width < ProseTextView.unlimited ? width : min(width, used.width), height: used.height)
    }

    static func dismantleNSView(_ view: ProseTextView, coordinator: ()) { view.clearSelection() }
}

/// Read-only text: selection, links, copy; "Quote" in its menu.
final class ProseTextView: NSTextView, NSTextViewDelegate {
    struct Pick { var text: String; var rect: CGRect; var x: CGFloat }
    static let unlimited: CGFloat = 100_000

    /// The message this text belongs to.
    var source: QuoteSource?
    var onPick: ((ProseTextView, Pick?) -> Void)?
    var onQuote: (() -> Void)?
    /// A link was clicked; false leaves it to the system.
    var onLink: ((URL) -> Bool)?
    var keeps: ((CGPoint) -> Bool)?

    // The text view does not own its storage.
    private let storage = NSTextStorage()
    /// A layout of its own for measuring at a width the view does not have.
    /// SwiftUI asks for such sizes while a side panel opens or the window is
    /// resized; with one layout for both, a height from the old width was kept
    /// and the row was too low or too high for its text.
    private lazy var ruler = {
        let ruler = NSLayoutManager(), box = NSTextContainer(size: CGSize(width: 400, height: CGFloat.greatestFiniteMagnitude))
        box.lineFragmentPadding = 0
        ruler.addTextContainer(box)
        storage.addLayoutManager(ruler)
        return (layout: ruler, box: box)
    }()
    private var shown: ProseContent?
    private var made: ProseMade?
    private var clickMonitor: Any?
    private var hasPick = false

    init() {
        // TextKit 1: measuring at a width is exact and direct.
        let layout = NSLayoutManager()
        let container = NSTextContainer(size: CGSize(width: 400, height: CGFloat.greatestFiniteMagnitude))
        container.lineFragmentPadding = 0
        layout.addTextContainer(container)
        storage.addLayoutManager(layout)
        super.init(frame: .zero, textContainer: container)
        isEditable = false
        isSelectable = true
        drawsBackground = false
        textContainerInset = .zero
        isVerticallyResizable = false
        isHorizontallyResizable = false
        container.widthTracksTextView = false
        delegate = self
        // Colour and line are the text's own: a mention has no line under it.
        linkTextAttributes = [.cursor: NSCursor.pointingHand]
    }

    func textView(_ textView: NSTextView, clickedOnLink link: Any, at charIndex: Int) -> Bool {
        guard let url = link as? URL ?? (link as? String).flatMap(URL.init(string:)) else { return true }
        return onLink?(url) ?? false
    }

    @available(*, unavailable) required init?(coder: NSCoder) { fatalError() }

    func show(_ content: ProseContent) {
        guard content != shown else { return }
        let made = ProseMade.of(content, after: shown), text = made.text
        shown = content
        let kept = selectedRange()
        let before = (string as NSString)
        self.made = made
        // While the bot writes, the text only grows: a selection stays.
        let keep = kept.length > 0 && NSMaxRange(kept) <= text.length
            && before.substring(with: kept) == (text.string as NSString).substring(with: kept)
        storage.setAttributedString(text)
        if keep { super.setSelectedRanges([NSValue(range: kept)], affinity: .downstream, stillSelecting: true) } else if kept.length > 0 { clearSelection() }
        needsDisplay = true
    }

    func size(width: CGFloat) -> CGSize {
        if let s = made?.sizes[width] { return s }
        let (ruler, box) = layout(for: width)
        if box.size.width != width { box.size = CGSize(width: width, height: .greatestFiniteMagnitude) }
        ruler.ensureLayout(for: box)
        var used = ruler.usedRect(for: box)
        // The used rect of a line that ends its paragraph reaches to the edge
        // of the container: the words themselves say how wide the text is.
        used.size.width = ruler.boundingRect(forGlyphRange: ruler.glyphRange(for: box), in: box).maxX
        // No line spacing under the last line.
        let s = CGSize(width: ceil(used.width), height: ceil(max(0, used.height - ProseBuilder.lineSpacing)))
        made?.sizes[width] = s
        return s
    }

    /// The view's own lines when they are as wide, or when it has no size yet:
    /// what is measured then is drawn next.
    private func layout(for width: CGFloat) -> (NSLayoutManager, NSTextContainer) {
        guard let layoutManager, let textContainer, frame.width == 0 || textContainer.size.width == width else { return (ruler.layout, ruler.box) }
        return (layoutManager, textContainer)
    }

    /// How far down some characters are.
    static func top(of range: NSRange, in content: ProseContent, width: CGFloat) -> CGFloat {
        let storage = NSTextStorage(attributedString: ProseMade.of(content).text)
        let layout = NSLayoutManager(), box = NSTextContainer(size: CGSize(width: width, height: .greatestFiniteMagnitude))
        box.lineFragmentPadding = 0
        layout.addTextContainer(box)
        storage.addLayoutManager(layout)
        return layout.boundingRect(forGlyphRange: layout.glyphRange(forCharacterRange: range, actualCharacterRange: nil), in: box).minY
    }

    override func setFrameSize(_ newSize: NSSize) {
        super.setFrameSize(newSize)
        if newSize.width > 0, textContainer?.size.width != newSize.width { textContainer?.size.width = newSize.width }
    }

    // MARK: Selection

    override func setSelectedRanges(_ ranges: [NSValue], affinity: NSSelectionAffinity, stillSelecting: Bool) {
        super.setSelectedRanges(ranges, affinity: affinity, stillSelecting: stillSelecting)
        if !stillSelecting { report() }
    }

    private func report() {
        let range = selectedRange()
        let text = range.length > 0 ? ProseBuilder.plain(storage.attributedSubstring(from: range)) : ""
        guard !text.isEmpty, let layoutManager, let textContainer else {
            if hasPick { hasPick = false; stopWatching(); onPick?(self, nil) }
            return
        }
        let glyphs = layoutManager.glyphRange(forCharacterRange: range, actualCharacterRange: nil)
        let rect = layoutManager.boundingRect(forGlyphRange: glyphs, in: textContainer)
        var x = rect.midX
        if let event = NSApplication.shared.currentEvent, event.window === window, [.leftMouseUp, .leftMouseDragged, .leftMouseDown].contains(event.type) {
            x = convert(event.locationInWindow, from: nil).x
        }
        // The bar goes above the selection, but not above what is on screen.
        var top = visibleRect.minY
        if let scroll = enclosingScrollView, visibleRect.minY > 0 { top += scroll.contentInsets.top }
        let y = min(max(rect.minY, top), rect.maxY)
        hasPick = true
        startWatching()
        onPick?(self, Pick(text: text, rect: CGRect(x: rect.minX, y: y, width: rect.width, height: rect.maxY - y), x: x))
    }

    func clearSelection() {
        if selectedRange().length > 0 { setSelectedRange(NSRange(location: 0, length: 0)) }
        stopWatching()
    }

    override func resignFirstResponder() -> Bool {
        let ok = super.resignFirstResponder()
        if ok { clearSelection() }
        return ok
    }

    /// A click anywhere else ends the selection, as on a web page.
    private func startWatching() {
        guard clickMonitor == nil else { return }
        clickMonitor = NSEvent.addLocalMonitorForEvents(matching: .leftMouseDown) { [weak self] event in
            guard let self, event.window === self.window, let content = self.window?.contentView else { return event }
            let inside = self.bounds.contains(self.convert(event.locationInWindow, from: nil))
            let p = content.convert(event.locationInWindow, from: nil)
            let point = CGPoint(x: p.x, y: content.isFlipped ? p.y : content.bounds.height - p.y)
            if !inside, self.keeps?(point) != true { self.clearSelection() }
            return event
        }
    }

    private func stopWatching() {
        if let clickMonitor { NSEvent.removeMonitor(clickMonitor) }
        clickMonitor = nil
    }

    override func viewWillMove(toWindow newWindow: NSWindow?) {
        super.viewWillMove(toWindow: newWindow)
        if newWindow == nil { clearSelection() }
    }

    override func cancelOperation(_ sender: Any?) {
        if selectedRange().length > 0 { clearSelection() } else { nextResponder?.cancelOperation(sender) }
    }

    // MARK: Copy and menu

    /// List markers as text, not the tabs that place them.
    override func copy(_ sender: Any?) {
        let text = ProseBuilder.plain(storage.attributedSubstring(from: selectedRange()))
        if !text.isEmpty { Clipboard.copy(text) }
    }

    @objc private func quoteSelection(_ sender: Any?) { onQuote?() }

    private func onSelection(_ event: NSEvent) -> Bool {
        let r = selectedRange()
        guard r.length > 0 else { return false }
        return NSLocationInRange(characterIndexForInsertion(at: convert(event.locationInWindow, from: nil)), r)
    }

    /// On the selection: the system's text menu, with Quote on top.
    /// Elsewhere: the message's own menu (reactions, reply, copy).
    override func rightMouseDown(with event: NSEvent) {
        if onSelection(event) { super.rightMouseDown(with: event) } else { nextResponder?.rightMouseDown(with: event) }
    }

    override func menu(for event: NSEvent) -> NSMenu? {
        guard onSelection(event) else { return nil }
        let menu = super.menu(for: event) ?? NSMenu()
        let quote = NSMenuItem(title: String(localized: "Quote"), action: #selector(quoteSelection(_:)), keyEquivalent: "")
        quote.target = self
        quote.image = NSImage(systemSymbolName: "text.quote", accessibilityDescription: nil)
        menu.insertItem(quote, at: 0)
        menu.insertItem(.separator(), at: 1)
        return menu
    }

    // MARK: Drawing

    /// The bar beside a quotation.
    override func drawBackground(in rect: NSRect) {
        super.drawBackground(in: rect)
        guard let layoutManager else { return }
        var bars: [Int: CGRect] = [:]
        storage.enumerateAttribute(ProseBuilder.quoteBars, in: NSRange(location: 0, length: storage.length)) { value, range, _ in
            guard let list = value as? [ProseBuilder.Bar] else { return }
            let glyphs = layoutManager.glyphRange(forCharacterRange: range, actualCharacterRange: nil)
            layoutManager.enumerateLineFragments(forGlyphRange: glyphs) { _, used, _, _, _ in
                for bar in list {
                    let r = CGRect(x: bar.x, y: used.minY, width: MarkdownMetrics.quoteBar, height: used.height - ProseBuilder.lineSpacing)
                    bars[bar.id] = bars[bar.id]?.union(r) ?? r
                }
            }
        }
        ProseBuilder.bar.setFill()
        for r in bars.values { NSBezierPath(roundedRect: r, xRadius: 1.5, yRadius: 1.5).fill() }
    }

    override func viewDidChangeEffectiveAppearance() {
        super.viewDidChangeEffectiveAppearance()
        needsDisplay = true
    }
}

/// Markdown blocks as one attributed string, with the sizes and spaces of
/// `MarkdownBlockView` (`MarkdownMetrics`).
enum ProseBuilder {
    struct Bar: Hashable { var id: Int; var x: CGFloat }
    static let quoteBars = NSAttributedString.Key("acorn.quoteBars")
    /// The LaTeX a formula was written as.
    static let formula = NSAttributedString.Key("acorn.formula")
    static let lineSpacing = MarkdownMetrics.lines

    // They follow the theme and light or dark by themselves.
    static let ink = NSColor(AcornColor.ink)
    static let inkSecondary = NSColor(AcornColor.inkSecondary)
    static let inkTertiary = NSColor(AcornColor.inkTertiary)
    static let accent = NSColor(AcornColor.accent)
    static let moss = NSColor(AcornColor.moss)
    static let bar = NSColor(AcornColor.hairlineStrong)

    static func build(_ content: ProseContent) -> NSAttributedString {
        switch content.body {
        case .blocks(let blocks):
            var run = Run(content: content)
            run.add(blocks, gap: MarkdownMetrics.blocks, indent: 0, color: NSColor(content.color))
            return run.out
        case .code(let code, let language):
            let font = NSFont.monospacedSystemFont(ofSize: TextScale.points(12), weight: .regular)
            let style = NSMutableParagraphStyle()
            style.lineSpacing = lineSpacing
            let styled = language.map { CodeHighlighter.highlight(code, language: $0) } ?? AttributedString(code)
            let out = NSMutableAttributedString(attributedString: inline(styled, font: font, color: ink, tokenFont: { .monospacedSystemFont(ofSize: TextScale.points(12), weight: .semibold) }))
            out.addAttribute(.paragraphStyle, value: style, range: NSRange(location: 0, length: out.length))
            return out
        }
    }

    /// The text as the user would type it: list markers without their tabs.
    static func plain(_ s: NSAttributedString) -> String {
        var text = s
        if s.containsAttachments(in: NSRange(location: 0, length: s.length)) {
            let words = NSMutableAttributedString(attributedString: s)
            words.enumerateAttribute(formula, in: NSRange(location: 0, length: s.length), options: .reverse) { value, range, _ in
                if let source = value as? String { words.replaceCharacters(in: range, with: source) }
            }
            text = words
        }
        return text.string
            .replacingOccurrences(of: "\t•\t", with: "- ")
            .replacingOccurrences(of: "\t☑\t", with: "- [x] ")
            .replacingOccurrences(of: "\t☐\t", with: "- [ ] ")
            .replacingOccurrences(of: #"(?m)^\t(\d+\.)\t"#, with: "$1 ", options: .regularExpression)
            .replacingOccurrences(of: "\u{2028}", with: "\n")
            .trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// Inline Markdown (already parsed) in AppKit's terms.
    static func inline(_ a: AttributedString, font: NSFont, color: NSColor, tokenFont: () -> NSFont, drawings: [String: Drawing] = [:]) -> NSAttributedString {
        let out = NSMutableAttributedString()
        for run in a.runs {
            var f = font
            var attributes: [NSAttributedString.Key: Any] = [.foregroundColor: color]
            if run[AttributeScopes.SwiftUIAttributes.FontAttribute.self] != nil { f = tokenFont() }
            if let intent = run.inlinePresentationIntent {
                let strong = intent.contains(.stronglyEmphasized)
                if intent.contains(.code) {
                    f = .monospacedSystemFont(ofSize: font.pointSize, weight: strong ? .bold : .regular)
                } else if strong {
                    f = .systemFont(ofSize: font.pointSize, weight: .bold)
                }
                if intent.contains(.emphasized) {
                    f = NSFont(descriptor: f.fontDescriptor.withSymbolicTraits(f.fontDescriptor.symbolicTraits.union(.italic)), size: f.pointSize) ?? f
                }
                if intent.contains(.strikethrough) { attributes[.strikethroughStyle] = NSUnderlineStyle.single.rawValue }
            }
            if let c = run[AttributeScopes.SwiftUIAttributes.ForegroundColorAttribute.self] { attributes[.foregroundColor] = NSColor(c) }
            if let c = run[AttributeScopes.SwiftUIAttributes.BackgroundColorAttribute.self] { attributes[.backgroundColor] = NSColor(c) }
            if let link = run.link {
                attributes[.link] = link
                attributes[.foregroundColor] = accent
                if run.underlineStyle != nil { attributes[.underlineStyle] = NSUnderlineStyle.single.rawValue }
            }
            attributes[.font] = f
            if let formula = run[FormulaAttribute.self] {
                attributes[ProseBuilder.formula] = formula.source
                guard let d = drawings[formula.tex] else {
                    out.append(NSAttributedString(string: MathText.readable(formula), attributes: attributes))
                    continue
                }
                let picture = NSTextAttachment()
                picture.image = NSImage(cgImage: d.image, size: d.size)
                picture.image?.accessibilityDescription = formula.tex
                picture.bounds = CGRect(x: 0, y: -d.depth, width: d.size.width, height: d.size.height)
                let s = NSMutableAttributedString(attachment: picture)
                s.addAttributes(attributes, range: NSRange(location: 0, length: s.length))
                out.append(s)
                continue
            }
            // A line break inside a paragraph is not a new paragraph.
            let text = String(a[run.range].characters)
            out.append(NSAttributedString(string: text, attributes: attributes))
        }
        return out
    }

    private struct Run {
        var content: ProseContent
        let out = NSMutableAttributedString()
        var bars: [Bar] = []
        var nextBar = 0

        init(content: ProseContent) { self.content = content }

        func words(_ text: String, font: NSFont, color: NSColor) -> NSAttributedString {
            var a = MarkdownCache.shared.attributed(text)
            if !content.links.isEmpty { a = content.links.apply(to: a) }
            if let t = content.tokens { a = t.highlight(a, font: .acornMessage) }
            if let m = content.marks { a = SearchMarks.apply(m, to: a, current: content.markCurrent) }
            let s = NSMutableAttributedString(attributedString: ProseBuilder.inline(a, font: font, color: color, tokenFont: { .systemFont(ofSize: font.pointSize, weight: .semibold) }, drawings: content.drawings))
            s.mutableString.replaceOccurrences(of: "\n", with: "\u{2028}", range: NSRange(location: 0, length: s.length))
            return s
        }

        struct Marker { var text: NSAttributedString; var width: CGFloat; static let gap = MarkdownMetrics.afterMarker }

        /// One paragraph. `indent` is where its text starts; a marker sits
        /// right-aligned before it.
        func paragraph(_ text: NSAttributedString, gap: CGFloat, indent: CGFloat, marker: Marker? = nil) {
            let style = NSMutableParagraphStyle()
            style.lineSpacing = ProseBuilder.lineSpacing
            style.paragraphSpacingBefore = out.length == 0 ? 0 : max(0, gap - ProseBuilder.lineSpacing)
            style.headIndent = indent
            style.firstLineHeadIndent = indent
            let line = NSMutableAttributedString()
            if let marker {
                style.firstLineHeadIndent = indent - marker.width - Marker.gap
                if text.string.startsRightToLeft {
                    // Counted from the right edge there. The marker's first tab
                    // would jump past its place and push the words to the next line.
                    style.baseWritingDirection = .rightToLeft
                    style.tabStops = [NSTextTab(textAlignment: .natural, location: indent)]
                    line.append(marker.text.attributedSubstring(from: NSRange(location: 1, length: marker.text.length - 1)))
                } else {
                    style.tabStops = [NSTextTab(textAlignment: .right, location: indent - Marker.gap), NSTextTab(textAlignment: .left, location: indent)]
                    line.append(marker.text)
                }
            }
            line.append(text)
            if out.length > 0 {
                // The break belongs to the paragraph before it.
                out.append(NSAttributedString(string: "\n", attributes: out.attributes(at: out.length - 1, effectiveRange: nil)))
            }
            let all = NSRange(location: 0, length: line.length)
            line.addAttribute(.paragraphStyle, value: style, range: all)
            if !bars.isEmpty { line.addAttribute(ProseBuilder.quoteBars, value: bars, range: all) }
            out.append(line)
        }

        /// `first`: the space above the first block; `gap`: between the others.
        mutating func add(_ blocks: [MarkdownBlock], first: CGFloat? = nil, gap: CGFloat, indent: CGFloat, color: NSColor, marker: Marker? = nil) {
            let base = NSFont.systemFont(ofSize: content.size)
            var marker = marker
            if let m = marker {
                // An item that does not start with words: its marker stands alone.
                switch blocks.first {
                case .paragraph, .heading: break
                default:
                    paragraph(NSAttributedString(string: "\u{200B}", attributes: [.font: base]), gap: first ?? gap, indent: indent, marker: m)
                    marker = nil
                }
            }
            for (i, block) in blocks.enumerated() {
                let space = i == 0 ? (first ?? gap) : gap
                switch block {
                case .heading(let level, let text):
                    let size = TextScale.points(MarkdownMetrics.headingPoints(level))
                    paragraph(words(text, font: .systemFont(ofSize: size, weight: .semibold), color: color), gap: space + MarkdownMetrics.aboveHeading, indent: indent, marker: marker)
                case .paragraph(let text):
                    paragraph(words(text, font: base, color: color), gap: space, indent: indent, marker: marker)
                case .list(let ordered, let start, let items):
                    let markers = items.enumerated().map { Self.marker($1, ordered: ordered, number: start + $0, font: base) }
                    let width = markers.map(\.width).max() ?? MarkdownMetrics.bulletWidth
                    for (j, item) in items.enumerated() {
                        add(item.blocks, first: j == 0 ? space : MarkdownMetrics.items, gap: MarkdownMetrics.blocksInItem, indent: indent + width + Marker.gap, color: color,
                            marker: Marker(text: markers[j].text, width: width))
                    }
                case .quote(let inner):
                    bars.append(Bar(id: nextBar, x: indent))
                    nextBar += 1
                    add(inner, first: space, gap: MarkdownMetrics.blocksInQuote, indent: indent + MarkdownMetrics.quoteBar + MarkdownMetrics.afterQuoteBar, color: ProseBuilder.inkSecondary)
                    bars.removeLast()
                case .link, .code, .command, .mermaid, .chart, .html, .pageBlock, .table, .rule, .math:
                    break // not prose, see `isProse`
                }
                marker = nil
            }
        }

        static func marker(_ item: MarkdownListItem, ordered: Bool, number: Int, font: NSFont) -> Marker {
            let sign: String, color: NSColor, least: CGFloat
            if let checked = item.checked {
                (sign, color, least) = (checked ? "☑" : "☐", checked ? ProseBuilder.moss : ProseBuilder.inkTertiary, 14)
            } else if ordered {
                (sign, color, least) = ("\(number).", ProseBuilder.inkSecondary, MarkdownMetrics.numberWidth)
            } else {
                (sign, color, least) = ("•", ProseBuilder.inkTertiary, MarkdownMetrics.bulletWidth)
            }
            let f = ordered ? NSFont.monospacedDigitSystemFont(ofSize: font.pointSize, weight: .regular) : font
            let attributes: [NSAttributedString.Key: Any] = [.font: f, .foregroundColor: color]
            let width = max(least, ceil((sign as NSString).size(withAttributes: attributes).width))
            return Marker(text: NSAttributedString(string: "\t\(sign)\t", attributes: attributes), width: width)
        }
    }
}
#endif
