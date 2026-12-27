import SwiftUI

// What a page on the iPhone needs to move and answer as the system's own
// apps do. The rules are in docs/DESIGN.md, "iPhone: with the system".

extension EnvironmentValues {
    /// Where the text of a row starts in the group around it.
    @Entry var groupInset: CGFloat = Space.m
    /// In a sheet that stands at half height now (`acornPartSheet`).
    @Entry var isPartSheet = false
}

extension Binding {
    /// True while the question is about this one: for a `confirmationDialog`
    /// on the row itself. On the iPhone it points at what it hangs on.
    func holds<Item: Identifiable & Sendable>(_ item: Item) -> Binding<Bool> where Value == Item?, Item.ID: Sendable {
        let id = item.id
        return Binding<Bool>(get: { wrappedValue?.id == id }, set: { if !$0, wrappedValue?.id == id { wrappedValue = nil } })
    }
}

#if os(iOS)
/// The ground of a sheet: the system's glass in one of half height, else the
/// page colour that groups stand out from.
struct SheetGround: ViewModifier {
    @Environment(\.isPartSheet) private var isPart
    func body(content: Content) -> some View {
        content.background { AcornColor.page.opacity(isPart ? 0 : 1).ignoresSafeArea().animation(Motion.quick, value: isPart) }
    }
}

/// Knows how high the sheet stands: glass at half height, a page when it is
/// pulled up. Left to itself the system then paints white under white groups.
private struct PartSheet: ViewModifier {
    var heights: Set<PresentationDetent>
    @State private var height: PresentationDetent
    init(heights: Set<PresentationDetent>) {
        self.heights = heights
        _height = State(initialValue: heights.first { $0 != .large } ?? .large)
    }
    func body(content: Content) -> some View {
        content.environment(\.isPartSheet, height != .large).presentationDetents(heights, selection: $height)
    }
}
#endif

private struct GroupRowInset: ViewModifier {
    var vertical: CGFloat
    @Environment(\.groupInset) private var inset
    func body(content: Content) -> some View {
        content.padding(.horizontal, inset).padding(.vertical, vertical)
    }
}

extension View {
    /// A group of rows on a page. iPhone: as the system's own grouped lists,
    /// without a border and cut to its corners, so that a pressed row fills
    /// it from edge to edge. Mac: a box with its hairline.
    @ViewBuilder func acornGroup() -> some View {
        #if os(iOS)
        let shape = RoundedRectangle(cornerRadius: Radius.card, style: .continuous)
        environment(\.groupInset, PageMetrics.rowInset)
            .background(AcornColor.surface).clipShape(shape).contentShape(.contextMenuPreview, shape)
        #else
        acornSurface()
        #endif
    }

    /// A box to write in. iPhone: a group of one row. Mac: a box with a hairline
    /// that shows where the cursor is.
    @ViewBuilder func acornField(isFocused: Bool = false, radius: CGFloat = Radius.m) -> some View {
        #if os(iOS)
        acornGroup()
        #else
        acornSurface(radius: radius, stroke: isFocused ? AcornColor.accent.opacity(0.5) : AcornColor.hairline)
        #endif
    }

    /// The words under a small title that say what a page is for. iPhone: in
    /// line with the titles of the groups.
    @ViewBuilder func acornPageNote() -> some View {
        #if os(iOS)
        padding(.horizontal, PageMetrics.labelInset)
        #else
        self
        #endif
    }

    /// The room around one row of a group. In a group its text starts where
    /// the system's rows start (`PageMetrics.rowInset`); a row that also stands
    /// in a card of the thread keeps the card's 12 points there.
    func groupRow(vertical: CGFloat) -> some View { modifier(GroupRowInset(vertical: vertical)) }

    /// A sheet that opens at half height. iPhone: it is the system's glass
    /// there and turns solid when it is pulled up, so its content paints no
    /// ground of its own (`SheetScaffold` sees to it).
    @ViewBuilder func acornPartSheet(_ heights: Set<PresentationDetent> = [.medium, .large]) -> some View {
        #if os(iOS)
        modifier(PartSheet(heights: heights))
        #else
        presentationDetents(heights)
        #endif
    }

    /// A page under another one: the title stands in the bar from the start,
    /// as in the system's Settings. Large titles are for the first page of a
    /// tab and for the pages of the Library.
    @ViewBuilder func acornInlineTitle() -> some View {
        #if os(iOS)
        navigationBarTitleDisplayMode(.inline)
        #else
        self
        #endif
    }

    /// The search field of a pushed page. It is there when the page arrives:
    /// left to itself the system hides it, and the page then jumps down by
    /// the height of the field with the first small drag.
    @ViewBuilder func acornSearch(_ text: Binding<String>, prompt: String) -> some View {
        #if os(iOS)
        searchable(text: text, placement: .navigationBarDrawer(displayMode: .always), prompt: Text(prompt))
        #else
        searchable(text: text, prompt: Text(prompt))
        #endif
    }
}

#if os(iOS)
/// The search of a page that needs one only when it is long.
struct PageSearch: ViewModifier {
    var isOn: Bool
    @Binding var text: String
    var prompt: String
    func body(content: Content) -> some View {
        if isOn { content.acornSearch($text, prompt: prompt) } else { content }
    }
}

// MARK: - Rows of a system list

/// A row of a `List` that opens something. It turns gray under the finger,
/// stays gray while its page is open and fades when the reader comes back,
/// as the rows of the system do. (A `listRowBackground` of one's own switches
/// the system's highlight off, and every list here has one.)
struct ListRowButton<Label: View>: View {
    var ground: Color = AcornColor.surface
    /// The page of this row is open over the list.
    var isOpen = false
    var insets = EdgeInsets(top: 11, leading: 16, bottom: 11, trailing: 16)
    var action: () -> Void
    @ViewBuilder var label: Label
    @State private var pressed = false

    var body: some View {
        Button(action: action) {
            // The insets belong to the button: a tap at the edge counts too.
            label.padding(insets).frame(maxWidth: .infinity, alignment: .leading)
        }
        .buttonStyle(PressReport(pressed: $pressed))
        .listRowInsets(EdgeInsets())
        .listRowBackground(ListRowGround(ground: ground, isMarked: pressed || isOpen))
    }
}

struct ListRowGround: View {
    var ground: Color
    var isMarked: Bool

    var body: some View {
        ground
            .overlay(AcornColor.hairlineStrong.opacity(isMarked ? 0.7 : 0))
            // At once under the finger, slowly when it goes.
            .animation(isMarked ? nil : .easeOut(duration: 0.35), value: isMarked)
    }
}

private struct PressReport: ButtonStyle {
    @Binding var pressed: Bool
    func makeBody(configuration: Configuration) -> some View {
        configuration.label.contentShape(Rectangle())
            .onChange(of: configuration.isPressed) { _, now in pressed = now }
    }
}

/// A group of rows in a `List`, with or without a title over it. Without one
/// the list keeps no room for it.
struct ListGroup<Rows: View>: View {
    var title: String?
    @ViewBuilder var rows: Rows
    init(_ title: String?, @ViewBuilder rows: () -> Rows) {
        self.title = title
        self.rows = rows()
    }
    var body: some View {
        if let title {
            Section { rows } header: { Text(title).acornSectionLabel().textCase(nil) }
                .listRowBackground(AcornColor.surface)
        } else {
            Section { rows }.listRowBackground(AcornColor.surface)
        }
    }
}

/// A row that opens a page: tile, words, arrow.
struct ListPageRow<Detail: View>: View {
    var symbol: String
    var tint: Color
    var title: String
    var text: String?
    var isOpen = false
    /// Off for a row that opens a sheet: the arrow stands for a page.
    var showsArrow = true
    var action: () -> Void
    @ViewBuilder var detail: Detail

    var body: some View {
        ListRowButton(isOpen: isOpen, action: action) {
            HStack(spacing: 12) {
                IconTile(symbol: symbol, tint: tint)
                VStack(alignment: .leading, spacing: 2) {
                    Text(title).font(.acornBody).foregroundStyle(AcornColor.ink)
                    if let text { Text(text).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(2) }
                }
                Spacer(minLength: 4)
                detail
                if showsArrow { RowChevron().accessibilityHidden(true) }
            }
        }
    }
}

extension ListPageRow where Detail == EmptyView {
    init(symbol: String, tint: Color, title: String, text: String? = nil, isOpen: Bool = false, showsArrow: Bool = true, action: @escaping () -> Void) {
        self.init(symbol: symbol, tint: tint, title: title, text: text, isOpen: isOpen, showsArrow: showsArrow, action: action) { EmptyView() }
    }
}

// MARK: - The bar

/// The middle of the bar over a thread: a picture, a name, and what goes on.
/// A button when it has something to open; the words can open something else.
struct ThreadTitle<Picture: View, Status: View>: View {
    var name: String
    var onPicture: (() -> Void)?
    var onWords: (() -> Void)?
    @ViewBuilder var picture: Picture
    @ViewBuilder var status: Status

    var body: some View {
        if let onPicture, let onWords {
            HStack(spacing: 0) {
                Button(action: onPicture) { face.padding(.trailing, 8).frame(minHeight: 44).contentShape(Rectangle()) }
                    .accessibilityLabel(name)
                    .accessibilityHint("Shows the details")
                    .accessibilityIdentifier("thread.title")
                Button(action: onWords) { words.frame(minHeight: 44).contentShape(Rectangle()) }
                    .accessibilityHint("Goes to what waits for you")
                    .accessibilityIdentifier("thread.waiting")
            }
            .buttonStyle(.plain)
            .frame(maxWidth: 250)
            .acornFloating(in: Capsule(), interactive: true)
        } else if let onPicture {
            Button(action: onPicture) { whole }
                .buttonStyle(.plain)
                .accessibilityHint("Shows the details")
                .accessibilityIdentifier("thread.title")
        } else { whole }
    }

    private var whole: some View {
        HStack(spacing: 8) { face; words }
            .frame(maxWidth: 250, minHeight: 44)
            .contentShape(Capsule())
            .acornFloating(in: Capsule(), interactive: true)
            .accessibilityElement(children: .combine)
    }

    // 32 pt in the 44 pt capsule: 6 pt all round, so the picture sits
    // in the capsule's round end.
    private var face: some View { picture.frame(width: 32, height: 32).padding(.leading, 6) }

    private var words: some View {
        VStack(alignment: .leading, spacing: 0) {
            Text(name).font(.system(.subheadline, weight: .semibold)).foregroundStyle(AcornColor.ink)
            HStack(spacing: 4) { status }.font(.caption2).foregroundStyle(AcornColor.inkSecondary)
        }
        .lineLimit(1)
        .padding(.trailing, 16)
    }
}

/// A page that starts with a big picture and a name of its own, such as a
/// bot's page: when the big name goes under the bar, it fades and the one in
/// the bar comes, so that the two are never read through each other.
private struct TitleUnderHero: ViewModifier {
    var title: String
    @Environment(\.accessibilityReduceMotion) private var still
    @State private var end: CGFloat = .infinity
    @State private var shows = false

    func body(content: Content) -> some View {
        content
            .environment(\.heroIsGone, shows)
            .onPreferenceChange(HeroEnd.self) { [$end] in $end.wrappedValue = $0 }
            .onScrollGeometryChange(for: Bool.self) { [end] g in g.contentOffset.y + g.contentInsets.top > end } action: { _, now in shows = now }
            // Also what the back button of the next page says.
            .navigationTitle(title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .principal) {
                    Text(title).font(.headline).foregroundStyle(AcornColor.ink).lineLimit(1)
                        .opacity(shows ? 1 : 0)
                        .offset(y: shows || still ? 0 : 8)
                        .animation(.easeOut(duration: 0.2), value: shows)
                        .accessibilityHidden(!shows)
                }
            }
    }
}

private struct HeroName: ViewModifier {
    @Environment(\.heroIsGone) private var gone
    func body(content: Content) -> some View {
        content
            .opacity(gone ? 0 : 1)
            .animation(.easeOut(duration: 0.15), value: gone)
            .background(GeometryReader { g in Color.clear.preference(key: HeroEnd.self, value: g.frame(in: .named(heroSpace)).maxY) })
    }
}

private extension EnvironmentValues {
    @Entry var heroIsGone = false
}

private nonisolated struct HeroEnd: PreferenceKey {
    static let defaultValue: CGFloat = .infinity
    static func reduce(value: inout CGFloat, nextValue: () -> CGFloat) { value = min(value, nextValue()) }
}

nonisolated private let heroSpace = "hero"

extension View {
    /// On the scroll view of a page whose name is marked with `heroName()`.
    func titleUnderHero(_ title: String) -> some View { modifier(TitleUnderHero(title: title)) }
    /// On the content of that scroll view.
    func heroContent() -> some View { coordinateSpace(.named(heroSpace)) }
    /// On the big name.
    func heroName() -> some View { modifier(HeroName()) }
}
#else
extension View {
    func heroContent() -> some View { self }
    func heroName() -> some View { self }
}
#endif
