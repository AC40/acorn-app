import SwiftUI

/// The search in one open thread: the words, the matches and the one shown.
@MainActor
@Observable
final class FindInThread {
    private(set) var isOpen = false
    var query = ""
    /// Matches oldest first; `current` points into it.
    private(set) var hits: [SearchHit] = []
    private(set) var current: Int?
    private(set) var more = false
    private(set) var searching = false
    private(set) var error: String?
    /// Counts up to put the keyboard in the find field.
    private(set) var keyboard = 0
    /// Words to mark in the loaded messages.
    private(set) var marks: SearchQuery?
    /// Where in its row the match is that the bar points at.
    @ObservationIgnored let hitPlace = HitPlace()
    /// Goes to a match in the thread.
    @ObservationIgnored var show: (SearchHit) -> Void = { _ in }

    func open() {
        isOpen = true
        keyboard += 1
        if !query.isEmpty { marks = SearchQuery(query) }
    }

    func close() {
        isOpen = false
        marks = nil
    }

    var counter: String {
        if searching && hits.isEmpty { return "" }
        guard !hits.isEmpty, let current else { return query.isEmpty ? "" : String(localized: "No matches") }
        return String(localized: "\(current + 1) of \(hits.count)\(more ? "+" : "")")
    }

    /// Runs the search for `query` in a bot's or a group's thread (debounced by the caller).
    func search(api: APIClient, botId: String, groupId: String? = nil) async {
        let text = query
        let words = SearchQuery(text)
        marks = words.isEmpty ? nil : words
        guard !words.isEmpty else {
            hits = []
            current = nil
            more = false
            error = nil
            return
        }
        searching = true
        defer { searching = false }
        do {
            let page = try await api.search(text, botId: groupId == nil ? botId : nil, groupId: groupId, limit: 200, newest: true)
            guard text == query else { return } // a newer search runs
            hits = page.hits.reversed()
            more = page.hasMore
            error = nil
            current = hits.isEmpty ? nil : hits.count - 1
            if let currentHit { show(currentHit) }
        } catch {
            guard text == query else { return }
            self.error = AcornError.from(error).message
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
            a[a.range(r, of: plain)].backgroundColor = current ? currentFill : fill
        }
        return a
    }

    /// A snippet from the server with its matched ranges marked.
    static func snippet(_ hit: SearchHit) -> AttributedString {
        let plain = hit.snippet
        var a = AttributedString(plain)
        for r in hit.snippetRanges {
            let place = a.range(r, of: plain)
            a[place].backgroundColor = fill
            a[place].foregroundColor = AcornColor.ink
        }
        return a
    }
}

extension AttributedString {
    /// The place of a range of `plain`, which is the text of this string.
    func range(_ r: Range<String.Index>, of plain: String) -> Range<Index> {
        let start = characters.index(startIndex, offsetBy: plain.distance(from: plain.startIndex, to: r.lowerBound))
        return start..<characters.index(start, offsetBy: plain.distance(from: r.lowerBound, to: r.upperBound))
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
                        focus.find.hitPlace.set(id, .init(score: score, y: $0.minY + offset($0.size)))
                    }
                    .onDisappear { focus.find.hitPlace.set(id, nil) }
            }
        }
    }
}

// MARK: - Find bar

/// "Find in thread": a field, the match count, up and down. It floats
/// over the top of the thread and changes nothing in its layout.
struct FindBar: View {
    var focus: ThreadFocus
    var botId: String
    @Environment(AcornStore.self) private var store
    @Environment(\.threadKind) private var kind
    @FocusState private var fieldFocused: Bool
    @State private var selection: TextSelection?
    #if os(iOS)
    /// A finger needs more room than the symbol.
    private static let target: CGFloat = 36, gap: CGFloat = 0, inset: CGFloat = 2
    #else
    private static let target: CGFloat = 20, gap: CGFloat = 4, inset: CGFloat = 6
    #endif

    private var find: FindInThread { focus.find }

    private func symbol(_ name: String) -> some View {
        Image(systemName: name).frame(width: Self.target, height: Self.target).contentShape(Rectangle())
    }

    private func close() {
        fieldFocused = false
        withAnimation(Motion.exit) { focus.closeFind() }
    }

    var body: some View {
        @Bindable var find = focus.find
        HStack(spacing: 8) {
            Image(systemName: "magnifyingglass").font(.system(size: 12, weight: .semibold)).foregroundStyle(AcornColor.inkTertiary)
            TextField("Find in thread", text: $find.query, selection: $selection)
                .textFieldStyle(.plain)
                .font(.acornBody)
                .focused($fieldFocused)
                .onSubmit { find.previous(); fieldFocused = true }
                #if os(macOS)
                .onKeyPress(.escape) { close(); return .handled }
                #else
                .submitLabel(.search)
                #endif
                .accessibilityIdentifier("find-field")
            if find.searching {
                ProgressView().controlSize(.mini)
            }
            Text(find.error ?? find.counter)
                .font(.acornCaption.monospacedDigit())
                .foregroundStyle(find.error == nil ? AcornColor.inkTertiary : AcornColor.rust)
                .lineLimit(1)
                .fixedSize()
            Divider().frame(height: 16)
            HStack(spacing: Self.gap) {
                Button { find.previous() } label: { symbol("chevron.up") }
                    .help(AppAction.findPrevious.hint(String(localized: "Previous match")))
                    .accessibilityLabel("Previous match")
                    .disabled(find.hits.isEmpty)
                Button { find.next() } label: { symbol("chevron.down") }
                    .help(AppAction.findNext.hint(String(localized: "Next match")))
                    .accessibilityLabel("Next match")
                    .disabled(find.hits.isEmpty)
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
        .task(id: find.query) {
            // Debounced: a search per pause in typing, not per key.
            try? await Task.sleep(for: .milliseconds(find.query.isEmpty ? 0 : 220))
            guard !Task.isCancelled else { return }
            await find.search(api: store.api, botId: botId, groupId: kind.group?.id)
        }
        .onChange(of: find.keyboard, initial: true) {
            fieldFocused = true
            guard !find.query.isEmpty else { return }
            // The old words are selected: typing starts a new search. (Focus
            // puts the cursor at their end, so this comes after it.)
            Task {
                try? await Task.sleep(for: .milliseconds(80))
                selection = TextSelection(range: find.query.startIndex..<find.query.endIndex)
            }
        }
    }
}
