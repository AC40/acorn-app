import SwiftUI

// MARK: - State of one open thread

/// What the thread view, its rows and the composer share: the message the
/// user replies to, find in the thread, and where to scroll.
@MainActor
@Observable
final class ThreadFocus {
    /// The quote above the message field.
    var replyTo: ReplyRef?
    /// A file named in the thread, shown with Quick Look.
    var preview: URL?
    /// The bots a message can name, by handle. Set only when it changes, so
    /// that the rows are not drawn again each time a bot's status does.
    var handles: [String: String] = [:]
    @ObservationIgnored let opener = LinkOpener()
    /// The thread these belong to.
    @ObservationIgnored weak var thread: ThreadStore?
    /// The picture the gallery opens at.
    var galleryStart: String?
    /// The one HTML result that runs in place.
    var liveResult: UUID?
    /// Long messages the reader opened. Kept here: rows come and go.
    var unfolded: Set<String> = []
    /// The message "Show less" was used on last.
    var refolded: Jump?
    /// Where in its row the match is that the find bar points at.
    @ObservationIgnored let hitPlace = HitPlace()
    /// Long answers before this place in the thread are folded.
    var foldsBefore = 0

    /// The thread's pictures, from this one; false when it is not among them.
    func showGallery(_ id: String) -> Bool {
        guard let thread, GalleryPicture.all(in: thread.items).contains(where: { $0.id == id }) else { return false }
        galleryStart = id
        return true
    }

    /// Passages the message quotes, each with its comment.
    var quotes: [DraftQuote] = []
    /// The quote whose comment gets the keyboard next.
    var commentFocus: String?
    /// A quote's comment has the keyboard.
    var isCommenting = false
    /// The unsent message to take back into the field (its outbox id).
    var editUnsent: String?
    /// Files dropped on the thread, for the message field.
    var dropped: [NSItemProvider] = []
    /// Files are held over the message field, which takes drops itself.
    var dropOnField = false
    /// The quoted file that is open.
    var openFile: FileReading?
    /// A short note for the bottom of the window.
    var notice: String?
    /// Bumped to put the keyboard in the message field (after "Reply").
    var composerFocus = 0

    // Find in thread
    var findOpen = false
    var findQuery = ""
    /// Matches oldest first; `current` points into it.
    private(set) var hits: [SearchHit] = []
    private(set) var current: Int?
    private(set) var more = false
    private(set) var searching = false
    private(set) var findError: String?
    /// Bumped to put the keyboard in the find field.
    var findFocus = 0
    /// Words to mark in the loaded messages.
    var marks: SearchQuery?

    /// The message to scroll to and flash; the thread view watches it.
    private(set) var jump: Jump?
    /// The message that glows for a moment after a jump.
    var flashItemId: String?

    struct Jump: Equatable {
        var itemId: String
        var seq: Int
        var token = UUID()
    }

    func go(to itemId: String, seq: Int) {
        jump = Jump(itemId: itemId, seq: seq)
    }

    func reply(to item: Item, quote: String? = nil) {
        guard item.isMessage else { return }
        replyTo = ReplyRef(item: item, quote: quote)
        composerFocus += 1
    }

    // MARK: Selected text

    /// Text selected in a message; a bar with Quote and Copy shows at it.
    private(set) var picked: TextPick?
    /// The bar's frame in the window: a click there keeps the selection.
    @ObservationIgnored var pickBarFrame = CGRect.null

    #if os(macOS)
    @ObservationIgnored private weak var pickView: ProseTextView?

    func pick(_ pick: TextPick, in view: ProseTextView) {
        if pickView !== view {
            let old = pickView
            pickView = view
            old?.clearSelection()
        }
        picked = pick
    }

    func dropPick(of view: ProseTextView) {
        guard pickView === view else { return }
        pickView = nil
        picked = nil
        pickBarFrame = .null
    }

    /// Quotes only the selected text. Several parts can go into one message.
    func quotePick() {
        guard let picked else { return }
        let s = picked.source
        pickView?.clearSelection()
        quote(MessageQuote(ReplyRef(itemId: s.itemId, seq: s.seq, author: s.author, quote: picked.text)))
    }
    #endif

    // MARK: Find

    func openFind() {
        findOpen = true
        findFocus += 1
        if !findQuery.isEmpty { marks = SearchQuery(findQuery) }
    }

    func closeFind() {
        findOpen = false
        marks = nil
        flashItemId = nil
    }

    var counter: String {
        if searching && hits.isEmpty { return "" }
        guard !hits.isEmpty, let current else { return findQuery.isEmpty ? "" : "No matches" }
        return "\(current + 1) of \(hits.count)\(more ? "+" : "")"
    }

    /// Runs the search for `findQuery` in a bot's or a group's thread (debounced by the caller).
    func search(api: APIClient?, botId: String, groupId: String? = nil) async {
        let text = findQuery
        let query = SearchQuery(text)
        marks = query.isEmpty ? nil : query
        guard let api, !query.isEmpty else {
            hits = []
            current = nil
            more = false
            findError = nil
            return
        }
        searching = true
        defer { searching = false }
        do {
            let page = try await api.search(text, botId: groupId == nil ? botId : nil, groupId: groupId, limit: 200, newest: true)
            guard text == findQuery else { return } // a newer search runs
            hits = page.hits.reversed()
            more = page.hasMore
            findError = nil
            current = hits.isEmpty ? nil : hits.count - 1
            if let current { show(hits[current]) }
        } catch {
            guard text == findQuery else { return }
            findError = AcornError.from(error).message
            hits = []
            current = nil
        }
    }

    /// The next match further down (newer); after the last it goes round.
    func next() { step(1) }
    /// The match further up (older).
    func previous() { step(-1) }

    private func step(_ delta: Int) {
        guard !hits.isEmpty else { return }
        let i = ((current ?? hits.count - 1) + delta + hits.count) % hits.count
        current = i
        show(hits[i])
    }

    private func show(_ hit: SearchHit) {
        go(to: hit.itemId, seq: hit.seq)
    }

    /// The match the bar points at (for ⌥⌘R while finding).
    var currentHit: SearchHit? { current.map { hits[$0] } }
}

// MARK: - Highlights

extension EnvironmentValues {
    /// Words of a search to mark in message text.
    @Entry var searchMarks: SearchQuery? = nil
    /// The message holds the match the find bar points at.
    @Entry var searchMarkCurrent = false
}

enum SearchMarks {
    static let fill = AcornColor.amber.opacity(0.32)
    /// The match the find bar points at stands out from the others.
    static let currentFill = AcornColor.amber.opacity(0.62)

    /// Marks the ranges of `a` that match the query.
    static func apply(_ query: SearchQuery, to source: AttributedString, current: Bool = false) -> AttributedString {
        var a = source
        let plain = String(a.characters)
        for r in query.matches(in: plain) {
            let lo = plain.distance(from: plain.startIndex, to: r.lowerBound)
            let len = plain.distance(from: r.lowerBound, to: r.upperBound)
            let start = a.characters.index(a.startIndex, offsetBy: lo)
            let end = a.characters.index(start, offsetBy: len)
            a[start..<end].backgroundColor = current ? currentFill : fill
        }
        return a
    }

    /// A snippet from the server with its matched ranges marked.
    static func snippet(_ hit: SearchHit) -> AttributedString {
        var a = AttributedString(hit.snippet)
        let plain = hit.snippet
        for r in hit.snippetRanges {
            let lo = plain.distance(from: plain.startIndex, to: r.lowerBound)
            let len = plain.distance(from: r.lowerBound, to: r.upperBound)
            let start = a.characters.index(a.startIndex, offsetBy: lo)
            let end = a.characters.index(start, offsetBy: len)
            a[start..<end].backgroundColor = fill
            a[start..<end].foregroundColor = AcornColor.ink
        }
        return a
    }
}

/// Where in its row the current match is. Each text of the message that has
/// words of the search reports its best place; the best of them counts.
@MainActor
final class HitPlace {
    static let space = "threadRow"
    struct Mark: Equatable { var score: Int; var y: CGFloat }
    private var marks: [UUID: Mark] = [:]
    var onChange: (() -> Void)?

    var y: CGFloat? {
        let best = marks.values.map(\.score).max()
        return marks.values.filter { $0.score == best }.map(\.y).min()
    }

    func set(_ id: UUID, _ mark: Mark?) {
        guard marks[id] != mark else { return }
        marks[id] = mark
        onChange?()
    }
}

/// Reports the place of the match in a text. `offset`: how far down in the
/// text it is, for the text's size.
struct MarksHit: ViewModifier {
    var score: Int?
    var offset: (CGSize) -> CGFloat
    @Environment(ThreadFocus.self) private var focus: ThreadFocus?
    @State private var id = UUID()

    func body(content: Content) -> some View {
        content.background {
            if let score, let focus {
                Color.clear
                    .onGeometryChange(for: CGRect.self) { $0.frame(in: .named(HitPlace.space)) } action: {
                        focus.hitPlace.set(id, .init(score: score, y: $0.minY + offset($0.size)))
                    }
                    .onDisappear { focus.hitPlace.set(id, nil) }
            }
        }
    }
}

// MARK: - Find bar

/// "Find in thread": a field, the match count, up and down. It floats
/// over the top of the thread and changes nothing in its layout.
struct FindBar: View {
    @Bindable var focus: ThreadFocus
    var botId: String
    @Environment(AcornStore.self) private var store
    @Environment(\.threadGroup) private var group
    @FocusState private var fieldFocused: Bool
    @State private var selection: TextSelection?
    #if os(iOS)
    /// A finger needs more room than the symbol.
    private static let target: CGFloat = 36, gap: CGFloat = 0, inset: CGFloat = 2
    #else
    private static let target: CGFloat = 20, gap: CGFloat = 4, inset: CGFloat = 6
    #endif

    private func symbol(_ name: String) -> some View {
        Image(systemName: name).frame(width: Self.target, height: Self.target).contentShape(Rectangle())
    }

    private func close() {
        fieldFocused = false
        withAnimation(Motion.exit) { focus.closeFind() }
    }

    var body: some View {
        HStack(spacing: 8) {
            Image(systemName: "magnifyingglass").font(.system(size: 12, weight: .semibold)).foregroundStyle(AcornColor.inkTertiary)
            TextField("Find in thread", text: $focus.findQuery, selection: $selection)
                .textFieldStyle(.plain)
                .font(.acornBody)
                .focused($fieldFocused)
                .onSubmit { focus.previous(); fieldFocused = true }
                #if os(macOS)
                .onKeyPress(.escape) { close(); return .handled }
                #else
                .submitLabel(.search)
                #endif
                .accessibilityIdentifier("find-field")
            if focus.searching {
                ProgressView().controlSize(.mini)
            }
            Text(focus.findError ?? focus.counter)
                .font(.acornCaption.monospacedDigit())
                .foregroundStyle(focus.findError == nil ? AcornColor.inkTertiary : AcornColor.rust)
                .lineLimit(1)
                .fixedSize()
            Divider().frame(height: 16)
            HStack(spacing: Self.gap) {
            Button { focus.previous() } label: { symbol("chevron.up") }
                .help(AppAction.findPrevious.hint("Previous match"))
                .accessibilityLabel("Previous match")
                .disabled(focus.hits.isEmpty)
            Button { focus.next() } label: { symbol("chevron.down") }
                .help(AppAction.findNext.hint("Next match"))
                .accessibilityLabel("Next match")
                .disabled(focus.hits.isEmpty)
            Button { close() } label: { symbol("xmark") }
                .help("Close (esc)")
                .accessibilityLabel("Close find")
            }
        }
        .buttonStyle(.plain)
        .font(.system(size: 12, weight: .semibold))
        .foregroundStyle(AcornColor.inkSecondary)
        .padding(.leading, 12).padding(.trailing, Self.target > 30 ? 4 : 8).padding(.vertical, Self.inset)
        .acornFloating(in: Capsule())
        .frame(maxWidth: 460)
        .task(id: focus.findQuery) {
            // Debounced: a search per pause in typing, not per key.
            try? await Task.sleep(for: .milliseconds(focus.findQuery.isEmpty ? 0 : 220))
            guard !Task.isCancelled else { return }
            await focus.search(api: store.api, botId: botId, groupId: group?.id)
        }
        .onChange(of: focus.findFocus, initial: true) {
            fieldFocused = true
            guard !focus.findQuery.isEmpty else { return }
            // The old words are selected: typing starts a new search. (Focus
            // puts the cursor at their end, so this comes after it.)
            Task {
                try? await Task.sleep(for: .milliseconds(80))
                selection = TextSelection(range: focus.findQuery.startIndex..<focus.findQuery.endIndex)
            }
        }
    }
}

// MARK: - Reply

/// Above the message field: who the reply goes to and the first line.
struct ReplyQuoteBar: View {
    var reply: ReplyRef
    var bot: Bot
    var onClose: () -> Void
    var onTap: () -> Void

    var body: some View {
        HStack(spacing: 8) {
            RoundedRectangle(cornerRadius: 1.5).fill(AcornColor.accent).frame(width: 3).frame(minHeight: 28)
            Button(action: onTap) {
                VStack(alignment: .leading, spacing: 1) {
                    Text("Reply to \(QuoteText.author(reply.author, bot: bot))")
                        .font(.acornCaption.weight(.semibold)).foregroundStyle(AcornColor.accent)
                    Text(QuoteText.body(reply))
                        .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(reply.quote == nil ? 1 : 3)
                        .multilineTextAlignment(.leading)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help("Show the message")
            Button(action: onClose) {
                Image(systemName: "xmark").font(.system(size: 10, weight: .bold)).foregroundStyle(AcornColor.inkTertiary)
                    .frame(width: 22, height: 22).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help("Don't reply (esc)")
            .accessibilityLabel("Cancel reply")
        }
        .fixedSize(horizontal: false, vertical: true)
        .padding(.horizontal, 10).padding(.vertical, 6)
        .accessibilityIdentifier("reply-bar")
    }
}

enum QuoteText {
    /// The selected part when there is one, else the start of the message.
    static func body(_ r: ReplyRef) -> String {
        if let q = r.quote, !q.isEmpty { return q }
        return r.excerpt.isEmpty ? "Message" : r.excerpt
    }

    /// Who wrote a quoted message, as the quote names them.
    static func author(_ a: Author, bot: Bot) -> String {
        switch a.type {
        case .user: return "you"
        case .bot: return a.id == bot.id || a.id == nil ? bot.name : (a.name ?? "a bot")
        case .routine: return a.name.map { "routine \($0)" } ?? "a routine"
        case .system: return "Acorn"
        }
    }
}

/// The quote above a reply in the thread. A click goes to the original.
struct QuotedReply: View {
    var reply: ReplyRef
    var bot: Bot
    var onTap: () -> Void

    var body: some View {
        Button(action: onTap) {
            HStack(spacing: 7) {
                RoundedRectangle(cornerRadius: 1.5).fill(AcornColor.accent.opacity(0.7)).frame(width: 3)
                VStack(alignment: .leading, spacing: 1) {
                    Text(QuoteText.author(reply.author, bot: bot).capitalizedFirst)
                        .font(.acornMicro.weight(.semibold)).foregroundStyle(AcornColor.accent)
                    Text(QuoteText.body(reply))
                        .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(reply.quote == nil ? 2 : 6)
                        .multilineTextAlignment(.leading)
                }
            }
            .fixedSize(horizontal: false, vertical: true)
            .padding(.horizontal, 8).padding(.vertical, 5)
            .background(AcornColor.sunken.opacity(0.7), in: RoundedRectangle(cornerRadius: Radius.m, style: .continuous))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help("Show the message")
        .accessibilityLabel("Reply to \(QuoteText.author(reply.author, bot: bot)): \(reply.excerpt)")
        .accessibilityHint("Shows the quoted message")
    }
}

extension String {
    var capitalizedFirst: String { prefix(1).uppercased() + dropFirst() }
    var lowercasedFirst: String { prefix(1).lowercased() + dropFirst() }
}

// MARK: - Reactions

/// Chips under a message: emoji and count; the user's own are marked. A
/// tap adds or takes away the user's reaction.
struct ReactionChips: View {
    var item: Item
    var alignment: HorizontalAlignment
    var onToggle: (String) -> Void

    var body: some View {
        let groups = item.reactionGroups
        FlowRow(spacing: 4, alignment: alignment) {
            ForEach(groups) { g in
                Button { onToggle(g.emoji) } label: {
                    HStack(spacing: 3) {
                        Text(g.emoji).font(.system(size: 13))
                        if g.count > 1 {
                            Text("\(g.count)").font(.acornMicro.monospacedDigit())
                                .foregroundStyle(g.mine ? AcornColor.accent : AcornColor.inkSecondary)
                        }
                    }
                    .padding(.horizontal, 7).frame(height: textScaled(22))
                    .acornPill(g.mine ? AcornColor.accentSoft : AcornColor.surface, stroke: g.mine ? AcornColor.accent.opacity(0.45) : AcornColor.hairline)
                    .contentShape(Capsule())
                }
                .buttonStyle(.plain)
                .help(help(g))
                .accessibilityLabel("\(g.emoji) \(g.count)\(g.mine ? ", yours" : "")")
                .accessibilityHint(g.mine ? "Removes your reaction" : "Adds your reaction")
                .transition(.pop)
            }
        }
    }

    func help(_ g: ReactionGroup) -> String {
        var who: [String] = []
        if g.mine { who.append("You") }
        who += g.botNames
        let names = who.isEmpty ? "" : who.joined(separator: ", ") + " · "
        return names + (g.mine ? "Click to remove" : "Click to add yours")
    }
}

/// Lays chips out in lines, left or right aligned.
struct FlowRow: Layout {
    var spacing: CGFloat
    var alignment: HorizontalAlignment

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let lines = arrange(width: proposal.width ?? .infinity, subviews: subviews)
        let width = lines.map(\.width).max() ?? 0
        let height = lines.reduce(0) { $0 + $1.height } + spacing * CGFloat(max(0, lines.count - 1))
        return CGSize(width: width, height: height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var y = bounds.minY
        for line in arrange(width: bounds.width, subviews: subviews) {
            var x = alignment == .trailing ? bounds.maxX - line.width : bounds.minX
            for i in line.indices {
                let size = subviews[i].sizeThatFits(.unspecified)
                subviews[i].place(at: CGPoint(x: x, y: y), proposal: ProposedViewSize(size))
                x += size.width + spacing
            }
            y += line.height + spacing
        }
    }

    private struct Line { var indices: [Int] = []; var width: CGFloat = 0; var height: CGFloat = 0 }

    private func arrange(width: CGFloat, subviews: Subviews) -> [Line] {
        var lines: [Line] = []
        var line = Line()
        for i in subviews.indices {
            let size = subviews[i].sizeThatFits(.unspecified)
            let needed = line.indices.isEmpty ? size.width : line.width + spacing + size.width
            if !line.indices.isEmpty, needed > width {
                lines.append(line)
                line = Line()
            }
            line.width = line.indices.isEmpty ? size.width : line.width + spacing + size.width
            line.height = max(line.height, size.height)
            line.indices.append(i)
        }
        if !line.indices.isEmpty { lines.append(line) }
        return lines
    }
}

/// The full emoji picker: the quick row and more by group.
struct EmojiPicker: View {
    var selected: (String) -> Bool
    var onPick: (String) -> Void
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 10) {
                section(nil, QuickReactions.emoji)
                ForEach(QuickReactions.more, id: \.name) { group in
                    section(group.name, group.emoji)
                }
            }
            .padding(12)
        }
        // Eight columns of 34, seven gaps of 4, the padding.
        .frame(width: 324, height: 320)
        #if os(iOS)
        .frame(maxWidth: .infinity)
        .presentationDetents([.medium])
        #endif
    }

    private func section(_ title: String?, _ list: [String]) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            if let title { Text(title).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary) }
            LazyVGrid(columns: Array(repeating: GridItem(.fixed(34), spacing: 4), count: 8), alignment: .leading, spacing: 4) {
                ForEach(list, id: \.self) { e in
                    Button {
                        onPick(e)
                        dismiss()
                    } label: {
                        Text(e).font(.system(size: 20))
                            .frame(width: textScaled(34), height: textScaled(34))
                            .background(selected(e) ? AcornColor.accentSoft : .clear, in: RoundedRectangle(cornerRadius: Radius.s, style: .continuous))
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(e)
                }
            }
        }
    }
}

// MARK: - Message chrome

/// What every message gets: the quote of a reply above it, reaction chips
/// under it, a menu (right click / long press), on the Mac actions on
/// hover and a bar on selected text, on the iPhone swipe right to reply, and a glow after a jump.
struct MessageChrome: ViewModifier {
    var item: Item
    var bot: Bot
    /// Where the chips line up: trailing under the user's bubble.
    var trailing: Bool
    /// Leading space of the bot's content (the avatar column on the Mac).
    var inset: CGFloat = 0

    @Environment(ThreadFocus.self) private var focus: ThreadFocus?
    @Environment(AcornStore.self) private var store
    /// The pointer is on the message's row or on the bar.
    @State private var hovering = false
    /// "More Reactions…" of the menu: the bar shows, for the picker to hang on.
    @State private var wantsPicker = false
    @State private var showsPicker = false
    @State private var swipe: CGFloat = 0
    @State private var selectsText = false

    func body(content: Content) -> some View {
        VStack(alignment: trailing ? .trailing : .leading, spacing: 5) {
            content
                .environment(\.searchMarks, focus?.marks)
                .environment(\.searchMarkCurrent, focus?.findOpen == true && focus?.currentHit?.itemId == item.id)
            if !item.reactions.isEmpty {
                ReactionChips(item: item, alignment: trailing ? .trailing : .leading, onToggle: toggle)
                    .padding(.leading, inset)
                    .transition(.reveal)
            }
        }
        #if os(macOS)
        .environment(\.quoteSource, item.isMessage && item.unsentId == nil ? QuoteSource(item) : nil)
        // The whole row counts, also the empty space beside short lines:
        // without this the pointer had to be on a letter.
        .background { Color.clear.contentShape(Rectangle()) }
        // At the top right corner, half above the message. The bar overlaps
        // its row, so the way to it has no gap, and it never lies on the
        // next message (where it looked like that one's). Of a message that
        // starts above the window it stays at the top of what is in view.
        .overlay(alignment: .topTrailing) {
            if showsBar {
                hoverBar
                    .offset(y: Self.barOffset)
                    .visualEffect { bar, g in
                        // The scroll view's space starts under the window's
                        // bar, where the text fades out for 28 points.
                        let hidden = 26 - (g.frame(in: .scrollView(axis: .vertical)).minY + Self.barOffset)
                        let room = (g.bounds(of: .named(TextPick.space))?.maxY ?? 0) - g.size.height - Self.barOffset
                        return bar.offset(y: max(0, min(hidden, room)))
                    }
                    .transition(.opacity.animation(Motion.fade))
            }
        }
        .onHover { hovering = $0 }
        .overlay(alignment: .topLeading) { pickBar }
        .coordinateSpace(.named(TextPick.space))
        #endif
        // Chips open in place, at the pace of a message; nothing jumps.
        .animation(Motion.gentle(Motion.standard), value: item.reactions)
        .background {
            if focus?.flashItemId == item.id {
                RoundedRectangle(cornerRadius: Radius.l, style: .continuous)
                    .fill(AcornColor.amber.opacity(0.14))
                    .padding(-6)
                    .transition(.opacity.animation(.easeOut(duration: 0.9)))
            }
        }
        #if os(iOS)
        .offset(x: swipe)
        .overlay(alignment: .leading) {
            if swipe > 0 {
                Image(systemName: "arrowshape.turn.up.left.fill")
                    .font(.system(size: 14, weight: .semibold))
                    .foregroundStyle(swipe > Self.swipeDistance ? AcornColor.accent : AcornColor.inkTertiary)
                    .frame(width: textScaled(30), height: textScaled(30))
                    .background(AcornColor.surface, in: Circle())
                    .offset(x: swipe - 40)
                    .opacity(min(1, swipe / Self.swipeDistance))
            }
        }
        .gesture(swipeGesture)
        .acornLiftGround(!trailing)
        #endif
        .contextMenu { if item.unsentId != nil { unsentMenu } else if item.isMessage { menu } else { copyOnly } }
        #if os(iOS)
        .popover(isPresented: $showsPicker) { picker }
        .sheet(isPresented: $selectsText) {
            SelectTextSheet(text: item.text ?? "") { focus?.quote(MessageQuote(ReplyRef(item: item, quote: $0))) }
        }
        #endif
    }

    private var picker: some View {
        EmojiPicker(selected: { item.hasUserReaction($0) }) { toggle($0) }
    }

    // MARK: Menu

    @ViewBuilder private var menu: some View {
        #if os(macOS)
        // A palette in a Mac context menu draws its emoji as tinted template
        // images (a lone blue square, or nothing): a submenu of plain rows.
        Menu {
            ForEach(QuickReactions.emoji, id: \.self) { e in
                Toggle(e, isOn: Binding(get: { item.hasUserReaction(e) }, set: { _ in toggle(e) }))
            }
            Divider()
            Button("More Reactions…") {
                wantsPicker = true
                Task { showsPicker = true }
            }
        } label: {
            Label("React", systemImage: "face.smiling")
        }
        #else
        ControlGroup {
            ForEach(QuickReactions.emoji, id: \.self) { e in
                Button(e) { toggle(e) }
            }
        }
        .controlGroupStyle(.palette)
        Button("More Reactions…", systemImage: "face.smiling") { showsPicker = true }
        #endif
        Divider()
        Button("Reply", systemImage: "arrowshape.turn.up.left") { focus?.reply(to: item) }
        #if os(iOS)
        if item.text?.isEmpty == false {
            Button("Select Text…", systemImage: "selection.pin.in.out") { selectsText = true }
        }
        #endif
        copyOnly
    }

    /// A message the server does not have yet: nobody can answer it.
    @ViewBuilder private var unsentMenu: some View {
        UnsentActions(item: item)
        Divider()
        copyOnly
    }

    @ViewBuilder private var copyOnly: some View {
        if let text = item.text, !text.isEmpty {
            Button("Copy", systemImage: "doc.on.doc") { Clipboard.copy(text) }
        }
        ReadAloudButton(item: item, bot: bot)
    }

    #if os(macOS)
    /// How far the bar reaches above the message.
    nonisolated static let barOffset: CGFloat = -20

    /// A routine's marker is a line in the thread, not a message to act on:
    /// its actions are in its menu.
    private var showsBar: Bool {
        guard item.isMessage, item.unsentId == nil, focus?.picked?.source.itemId != item.id else { return false }
        return (hovering && item.kind != .routineRun) || wantsPicker || showsPicker
    }

    private var hoverBar: some View {
        ActionBar {
            ForEach(QuickReactions.emoji.prefix(3), id: \.self) { e in
                Button { toggle(e) } label: { Text(e).font(.system(size: 14)) }
                    .help(item.hasUserReaction(e) ? "Remove \(e)" : "React \(e)")
            }
            Button { showsPicker = true } label: { Image(systemName: "face.smiling") }
                .help("More reactions")
                .accessibilityLabel("More reactions")
                .popover(isPresented: $showsPicker, arrowEdge: .bottom) { picker }
                .onChange(of: showsPicker) { _, shows in if !shows { wantsPicker = false } }
            ActionBarDivider()
            Button { focus?.reply(to: item) } label: { Image(systemName: "arrowshape.turn.up.left") }
                .help("Reply")
                .accessibilityLabel("Reply")
            if let text = item.text, !text.isEmpty {
                Button { Clipboard.copy(text) } label: { Image(systemName: "doc.on.doc") }
                    .help("Copy")
                    .accessibilityLabel("Copy")
            }
            ReadAloudButton(item: item, bot: bot).labelStyle(.iconOnly)
        }
        .buttonStyle(.acornIcon(size: 24))
        .accessibilityIdentifier("message-actions")
    }

    @State private var pickBarWidth: CGFloat = 140

    /// Quote and Copy, just above selected text (as in T3 Code).
    @ViewBuilder private var pickBar: some View {
        if let pick = focus?.picked, pick.source.itemId == item.id {
            ActionBar {
                Button { focus?.quotePick() } label: { Label("Quote", systemImage: "text.quote") }
                    .help("Quote this part in your message. Quote more parts to comment on each.")
                ActionBarDivider()
                Button { Clipboard.copy(pick.text) } label: { Label("Copy", systemImage: "doc.on.doc") }
            }
            .buttonStyle(.acornBar)
            .accessibilityIdentifier("selection-actions")
            .onGeometryChange(for: CGRect.self) { $0.frame(in: .global) } action: {
                focus?.pickBarFrame = $0
                pickBarWidth = $0.width
            }
            .offset(x: max(0, pick.x - pickBarWidth / 2), y: pick.rect.minY - ActionBar<EmptyView>.height - 4)
            .transition(.opacity.animation(Motion.fade))
        }
    }
    #endif

    #if os(iOS)
    static let swipeDistance: CGFloat = 56

    private var swipeGesture: ReplySwipe {
        ReplySwipe(isEnabled: item.isMessage && item.unsentId == nil) { x in
            let reached = swipe <= Self.swipeDistance && x > Self.swipeDistance
            swipe = x < Self.swipeDistance ? max(0, x) : Self.swipeDistance + (x - Self.swipeDistance) * 0.25
            if reached { Haptics.tap() }
        } onEnd: { done in
            if done, swipe > Self.swipeDistance { focus?.reply(to: item) }
            withAnimation(Motion.gentle(Motion.quick)) { swipe = 0 }
        }
    }
    #endif

    private func toggle(_ emoji: String) {
        Haptics.tap()
        let thread = store.thread(for: bot)
        Task {
            do { try await thread.toggleReaction(itemId: item.id, emoji: emoji) } catch { store.lastError = AcornError.from(error) }
        }
    }
}

#if os(iOS)
/// A pull to the right on a message. It begins only for a clear move to the
/// right: a `DragGesture` begins with any move, and in a quick flick it came
/// before the scroll view, which then did not scroll.
private struct ReplySwipe: UIGestureRecognizerRepresentable {
    var isEnabled: Bool
    var onMove: (CGFloat) -> Void
    /// False: it was broken off.
    var onEnd: (Bool) -> Void

    final class Coordinator: NSObject, UIGestureRecognizerDelegate {
        func gestureRecognizerShouldBegin(_ g: UIGestureRecognizer) -> Bool {
            guard let pan = g as? UIPanGestureRecognizer else { return false }
            let t = pan.translation(in: pan.view), v = pan.velocity(in: pan.view)
            let d = t == .zero ? v : t
            return d.x > 0 && d.x > abs(d.y) * 1.6
        }
    }

    func makeCoordinator(converter: CoordinateSpaceConverter) -> Coordinator { Coordinator() }

    func makeUIGestureRecognizer(context: Context) -> UIPanGestureRecognizer {
        let pan = UIPanGestureRecognizer()
        pan.maximumNumberOfTouches = 1
        pan.delegate = context.coordinator
        pan.isEnabled = isEnabled
        return pan
    }

    func updateUIGestureRecognizer(_ pan: UIPanGestureRecognizer, context: Context) { pan.isEnabled = isEnabled }

    func handleUIGestureRecognizerAction(_ pan: UIPanGestureRecognizer, context: Context) {
        switch pan.state {
        case .began, .changed: onMove(pan.translation(in: pan.view).x)
        case .ended: onEnd(true)
        case .cancelled, .failed: onEnd(false)
        default: break
        }
    }
}
#endif

/// A task's thread is work to look at, and a side question is kept apart: their messages have only
/// "Copy" (no reactions, no reply).
private struct ThreadChrome: ViewModifier {
    var item: Item
    var bot: Bot
    var trailing: Bool
    var inset: CGFloat
    @Environment(\.threadTask) private var task
    @Environment(\.threadSide) private var side
    @State private var selectsText = false

    func body(content: Content) -> some View {
        Group {
            if task == nil, side == nil {
                content.modifier(MessageChrome(item: item, bot: bot, trailing: trailing, inset: inset))
            } else {
                content
                #if os(iOS)
                .acornLiftGround(!trailing)
                #endif
                .contextMenu {
                    if let text = item.text, !text.isEmpty {
                        #if os(iOS)
                        Button("Select Text…", systemImage: "selection.pin.in.out") { selectsText = true }
                        #endif
                        Button("Copy", systemImage: "doc.on.doc") { Clipboard.copy(text) }
                    }
                    ReadAloudButton(item: item, bot: bot)
                }
                #if os(iOS)
                .sheet(isPresented: $selectsText) { SelectTextSheet(text: item.text ?? "", onQuote: nil) }
                #endif
            }
        }
        #if os(iOS)
        // A long press is for the whole message (its menu), not for one paragraph of it.
        .environment(\.selectsTextInPlace, false)
        #endif
    }
}

extension View {
    func messageChrome(_ item: Item, bot: Bot, trailing: Bool = false, inset: CGFloat = 0) -> some View {
        modifier(ThreadChrome(item: item, bot: bot, trailing: trailing, inset: inset))
    }
}

#if os(iOS)
/// The whole text of a message, to select parts of it: the system's menu on
/// the selection copies or shares it, and the selected part can become a
/// quote. (On the phone a long press on a message opens its menu, so text is
/// selected here.)
struct SelectTextSheet: View {
    var text: String
    /// Nil where nobody can be answered (a task, a side question).
    var onQuote: ((String) -> Void)?
    @State private var part = ""
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        SheetScaffold("Select Text", cancelTitle: "Done", confirm: onQuote.map { quote in
            SheetConfirm("Quote", disabled: part.isEmpty) {
                quote(part)
                dismiss()
            }
        }) {
            VStack(alignment: .leading, spacing: 10) {
                Text(onQuote == nil ? "Hold a word, then drag the ends over the part you want."
                                    : "Hold a word, then drag the ends over the part you want. Copy it, or quote it in your answer.")
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                    .fixedSize(horizontal: false, vertical: true)
                SelectableText(text: String(MarkdownCache.shared.attributed(text).characters), selected: $part)
            }
            .padding(.horizontal, 16)
            .background(AcornColor.canvas)
        }
        .presentationDetents([.medium, .large])
    }
}

private struct SelectableText: UIViewRepresentable {
    var text: String
    @Binding var selected: String

    func makeUIView(context: Context) -> UITextView {
        let v = UITextView()
        v.isEditable = false
        v.backgroundColor = .clear
        v.font = .preferredFont(forTextStyle: .body)
        v.adjustsFontForContentSizeCategory = true
        v.textColor = UIColor(AcornColor.ink)
        v.textContainer.lineFragmentPadding = 0
        v.delegate = context.coordinator
        v.text = text
        return v
    }

    func updateUIView(_ v: UITextView, context: Context) { context.coordinator.parent = self }
    func makeCoordinator() -> Coordinator { Coordinator(self) }

    final class Coordinator: NSObject, UITextViewDelegate {
        var parent: SelectableText
        init(_ parent: SelectableText) { self.parent = parent }
        func textViewDidChangeSelection(_ v: UITextView) {
            let part = (v.text as NSString).substring(with: v.selectedRange).trimmingCharacters(in: .whitespacesAndNewlines)
            Task { @MainActor in if parent.selected != part { parent.selected = part } }
        }
    }
}
#endif
