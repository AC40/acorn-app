import SwiftUI

extension EnvironmentValues {
    @Entry var groupInset: CGFloat = Space.m
    @Entry var isPartSheet = false
}

extension Binding {
    func holds<Item: Identifiable & Sendable>(_ item: Item) -> Binding<Bool> where Value == Item?, Item.ID: Sendable {
        let id = item.id
        return Binding<Bool>(get: { wrappedValue?.id == id }, set: { if !$0, wrappedValue?.id == id { wrappedValue = nil } })
    }
}

#if os(iOS)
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
    @ViewBuilder func acornGroup() -> some View {
        #if os(iOS)
        let shape = RoundedRectangle(cornerRadius: Radius.card, style: .continuous)
        environment(\.groupInset, PageMetrics.rowInset)
            .background(AcornColor.surface).clipShape(shape).contentShape(.contextMenuPreview, shape)
        #else
        acornSurface()
        #endif
    }

    @ViewBuilder func acornField(isFocused: Bool = false, radius: CGFloat = Radius.m) -> some View {
        #if os(iOS)
        acornGroup()
        #else
        acornSurface(radius: radius, stroke: isFocused ? AcornColor.accent.opacity(0.5) : AcornColor.hairline)
        #endif
    }

    @ViewBuilder func acornPageNote() -> some View {
        #if os(iOS)
        padding(.horizontal, PageMetrics.labelInset)
        #else
        self
        #endif
    }

    func groupRow(vertical: CGFloat) -> some View { modifier(GroupRowInset(vertical: vertical)) }

    @ViewBuilder func acornPartSheet(_ heights: Set<PresentationDetent> = [.medium, .large]) -> some View {
        #if os(iOS)
        modifier(PartSheet(heights: heights))
        #else
        presentationDetents(heights)
        #endif
    }

    @ViewBuilder func acornInlineTitle() -> some View {
        #if os(iOS)
        navigationBarTitleDisplayMode(.inline)
        #else
        self
        #endif
    }

    @ViewBuilder func acornSearch(_ text: Binding<String>, prompt: String) -> some View {
        #if os(iOS)
        searchable(text: text, placement: .navigationBarDrawer(displayMode: .always), prompt: Text(prompt))
        #else
        searchable(text: text, prompt: Text(prompt))
        #endif
    }
}

#if os(iOS)
struct PageSearch: ViewModifier {
    var isOn: Bool
    @Binding var text: String
    var prompt: String
    func body(content: Content) -> some View {
        if isOn { content.acornSearch($text, prompt: prompt) } else { content }
    }
}

/// A row of a `List` that opens something. It turns gray under the finger,
/// stays gray while its page is open and fades when the reader comes back,
/// as the rows of the system do. (A `listRowBackground` of one's own switches
/// the system's highlight off, and every list here has one.)
struct ListRowButton<Label: View>: View {
    var ground: Color = AcornColor.surface
    var isOpen = false
    var insets = EdgeInsets(top: 11, leading: 16, bottom: 11, trailing: 16)
    var action: () -> Void
    @ViewBuilder var label: Label
    @State private var pressed = false

    var body: some View {
        Button(action: action) {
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

struct ListPageRow<Detail: View>: View {
    var symbol: String
    var tint: Color
    var title: String
    var text: String?
    var isOpen = false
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

struct ThreadTitle<Picture: View, Others: View, Status: View>: View {
    var name: String
    var onPicture: (() -> Void)?
    var onWords: (() -> Void)?
    var hasOthers = false
    @ViewBuilder var picture: Picture
    @ViewBuilder var others: Others
    @ViewBuilder var status: Status

    var body: some View {
        if let onPicture, let onWords {
            HStack(spacing: 0) {
                opener(onPicture) { face.padding(.trailing, 8).frame(minHeight: 44).contentShape(Rectangle()) }
                    .accessibilityLabel(name)
                    .accessibilityHint("Shows the details")
                    .accessibilityIdentifier("thread.title")
                opener(onWords) { words.frame(minHeight: 44).contentShape(Rectangle()) }
                    .accessibilityHint("Goes to what waits for you")
                    .accessibilityIdentifier("thread.waiting")
            }
            .buttonStyle(.plain)
            .frame(maxWidth: 250)
            .acornFloating(in: Capsule(), holdsButtons: true, besideBarButtons: true)
        } else if let onPicture {
            opener(onPicture) { whole }
                .buttonStyle(.acornFloating(in: Capsule(), besideBarButtons: true))
                .accessibilityHint("Shows the details")
                .accessibilityIdentifier("thread.title")
        } else { whole.acornFloating(in: Capsule(), besideBarButtons: true) }
    }

    @ViewBuilder private func opener(_ tap: @escaping () -> Void, @ViewBuilder label: () -> some View) -> some View {
        if hasOthers {
            Menu { others } label: { label() } primaryAction: { tap() }
                .menuStyle(.button).menuIndicator(.hidden).menuOrder(.fixed)
        } else {
            Button(action: tap, label: label)
        }
    }

    private var whole: some View {
        HStack(spacing: 8) { face; words }
            .frame(maxWidth: 250, minHeight: 44)
            .accessibilityElement(children: .combine)
    }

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

extension ThreadTitle where Others == EmptyView {
    init(name: String, @ViewBuilder picture: () -> Picture, @ViewBuilder status: () -> Status) {
        self.init(name: name, picture: picture, others: { EmptyView() }, status: status)
    }
}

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
    func titleUnderHero(_ title: String) -> some View { modifier(TitleUnderHero(title: title)) }
    func heroContent() -> some View { coordinateSpace(.named(heroSpace)) }
    func heroName() -> some View { modifier(HeroName()) }
}
#else
extension View {
    func heroContent() -> some View { self }
    func heroName() -> some View { self }
}
#endif
