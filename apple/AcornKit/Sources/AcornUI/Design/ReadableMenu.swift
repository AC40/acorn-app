import SwiftUI

extension EnvironmentValues {
    @Entry var isHeldOpen = false
}

extension View {
    func readableMenu<Items: View>(of message: some View, trailing: Bool, @ViewBuilder items: @escaping () -> Items) -> some View {
        #if os(iOS)
        modifier(ReadableMenu(message: message, trailing: trailing, items: items))
        #else
        steadyMenu(items: items)
        #endif
    }

    func menuPalette() -> some View { modifier(MenuPalette()) }
}

private struct MenuPalette: ViewModifier {
    @Environment(\.isHeldOpen) private var isHeldOpen

    func body(content: Content) -> some View {
        #if os(iOS)
        if isHeldOpen { content.controlGroupStyle(HeldPalette()) } else { content.controlGroupStyle(.palette) }
        #else
        content.controlGroupStyle(.palette)
        #endif
    }
}

nonisolated struct HeldPlacement: Equatable {
    static let gap: CGFloat = 10
    static let longestShare: CGFloat = 0.42
    static let menuShare: CGFloat = 0.6

    var message: CGRect
    var menu: CGRect

    static func isTooLongForTheSystemMenu(_ height: CGFloat, screen: CGFloat) -> Bool { height > screen * longestShare }

    init(room: CGSize, top: CGFloat, message: CGSize, menu: CGSize, trailing: Bool) {
        let menuHeight = min(menu.height, room.height * Self.menuShare)
        let messageHeight = min(message.height, room.height - menuHeight - Self.gap)
        let y = min(max(top, 0), room.height - messageHeight - Self.gap - menuHeight)
        self.message = CGRect(x: 0, y: y, width: room.width, height: messageHeight)
        self.menu = CGRect(x: trailing ? room.width - menu.width : 0, y: y + messageHeight + Self.gap, width: menu.width, height: menuHeight)
    }

    static func hiddenAbove(top: CGFloat) -> CGFloat { max(0, -top) }
}

#if os(iOS)
private struct HeldPlace: Identifiable, Equatable {
    let id = UUID()
    var origin: CGPoint
    var width: CGFloat
}

private struct ReadableMenu<Message: View, Items: View>: ViewModifier {
    var message: Message
    var trailing: Bool
    @ViewBuilder var items: () -> Items
    @State private var isLong = false
    @State private var kept = Kept()
    @State private var held: HeldPlace?

    private final class Kept {
        var width: CGFloat = 0
        var chosen: (() -> Void)?

        func runChosen() {
            let action = chosen
            chosen = nil
            action?()
        }
    }

    func body(content: Content) -> some View {
        content
            .onGeometryChange(for: Bool.self) { g in
                HeldPlacement.isTooLongForTheSystemMenu(g.size.height, screen: g.bounds(of: .scrollView)?.height ?? .infinity)
            } action: { isLong = $0 && UIDevice.current.userInterfaceIdiom == .phone }
            .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { kept.width = $0 }
            .contextMenu { if !isLong { items() } }
            .gesture(MessageHold(isEnabled: isLong, onHold: open))
            .accessibilityActions { if isLong { Button("Show Menu") { open(at: nil) } } }
            .fullScreenCover(item: $held, onDismiss: kept.runChosen) { place in
                HeldMessage(place: place, trailing: trailing, message: message, items: items) { action in
                    kept.chosen = action
                    change { held = nil }
                }
                    .presentationBackground(.clear)
            }
    }

    private func open(at origin: CGPoint?) {
        Haptics.press()
        let side = (UIScreen.main.bounds.width - kept.width) / 2
        change { held = HeldPlace(origin: origin ?? CGPoint(x: side, y: .infinity), width: kept.width) }
    }

    private func change(_ set: () -> Void) {
        var atOnce = Transaction()
        atOnce.disablesAnimations = true
        withTransaction(atOnce, set)
    }
}

private struct MessageHold: UIGestureRecognizerRepresentable {
    var isEnabled: Bool
    var onHold: (CGPoint) -> Void

    func makeUIGestureRecognizer(context: Context) -> UILongPressGestureRecognizer {
        let press = UILongPressGestureRecognizer()
        press.isEnabled = isEnabled
        return press
    }

    func updateUIGestureRecognizer(_ press: UILongPressGestureRecognizer, context: Context) { press.isEnabled = isEnabled }

    func handleUIGestureRecognizerAction(_ press: UILongPressGestureRecognizer, context: Context) {
        guard press.state == .began else { return }
        let inWindow = context.converter.location(in: .global), inMessage = context.converter.localLocation
        onHold(CGPoint(x: inWindow.x - inMessage.x, y: inWindow.y - inMessage.y))
    }
}

private struct HeldMessage<Message: View, Items: View>: View {
    private static var end: CGFloat { 12 }

    var place: HeldPlace
    var trailing: Bool
    var message: Message
    @ViewBuilder var items: () -> Items
    var onClosed: ((() -> Void)?) -> Void
    @State private var shows = false
    @ScaledMetric(relativeTo: .body) private var menuWidth: CGFloat = 250
    @State private var scrolled: ScrollPosition?
    @Environment(\.accessibilityReduceMotion) private var still

    private var side: CGFloat { trailing ? 0 : 8 }
    private var scale: CGFloat { shows || still ? 1 : 0.96 }

    var body: some View {
        GeometryReader { g in
            let top = place.origin.y - Self.end - g.frame(in: .global).minY
            ZStack(alignment: .topLeading) {
                Button { close() } label: { HeldGround() }
                    .buttonStyle(.plain)
                    .accessibilityLabel("Close")
                    .accessibilitySortPriority(-1)
                HeldLayout(top: top, trailing: trailing) {
                    readable(top: top)
                    menu
                }
                .padding(.horizontal, place.origin.x - side)
            }
            .opacity(shows ? 1 : 0)
        }
        .accessibilityElement(children: .contain)
        .accessibilityAddTraits(.isModal)
        .accessibilityAction(.escape) { close() }
        .onAppear { withAnimation(Motion.enter) { shows = true } }
    }

    private func readable(top: CGFloat) -> some View {
        ScrollView {
            message
                .environment(\.isHeldOpen, true)
                .allowsHitTesting(false)
                .frame(width: place.width)
                .padding(.horizontal, side).padding(.vertical, Self.end)
        }
        .defaultScrollAnchor(.top)
        .scrollPosition(Binding(get: { scrolled ?? ScrollPosition(y: HeldPlacement.hiddenAbove(top: top)) }, set: { scrolled = $0 }))
        .scrollBounceBehavior(.basedOnSize)
        .modifier(HeldEdges(fades: trailing, height: Self.end))
        .scaleEffect(scale)
    }

    private var menu: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 0) { items() }
                .environment(\.isHeldOpen, true)
                .buttonStyle(HeldRow(choose: close))
                .font(.system(.footnote)).foregroundStyle(AcornColor.inkSecondary)
                .padding(.horizontal, 20).padding(.vertical, 10)
        }
        .scrollBounceBehavior(.basedOnSize)
        .frame(maxWidth: menuWidth)
        .acornFloating(radius: Radius.card)
        .scaleEffect(scale, anchor: trailing ? .topTrailing : .topLeading)
    }

    private func close(then action: (() -> Void)? = nil) {
        withAnimation(Motion.exit) { shows = false } completion: { onClosed(action) }
    }
}

private struct HeldEdges: ViewModifier {
    var fades: Bool
    var height: CGFloat

    func body(content: Content) -> some View {
        if fades {
            content.mask {
                VStack(spacing: 0) {
                    LinearGradient(colors: [.clear, .black], startPoint: .top, endPoint: .bottom).frame(height: height)
                    Color.black
                    LinearGradient(colors: [.black, .clear], startPoint: .top, endPoint: .bottom).frame(height: height)
                }
            }
        } else {
            content.background(AcornColor.canvas).acornClipped(stroke: .clear)
        }
    }
}

private struct HeldLayout: Layout {
    var top: CGFloat
    var trailing: Bool

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize { proposal.replacingUnspecifiedDimensions() }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let free = ProposedViewSize(width: bounds.width, height: nil)
        let places = HeldPlacement(room: bounds.size, top: top, message: subviews[0].sizeThatFits(free), menu: subviews[1].sizeThatFits(free), trailing: trailing)
        for (view, place) in zip(subviews, [places.message, places.menu]) {
            view.place(at: CGPoint(x: bounds.minX + place.minX, y: bounds.minY + place.minY), proposal: ProposedViewSize(place.size))
        }
    }
}

private struct HeldRow: PrimitiveButtonStyle {
    var choose: ((() -> Void)?) -> Void

    func makeBody(configuration: Configuration) -> some View {
        Button(role: configuration.role) {
            choose { configuration.trigger() }
        } label: { configuration.label }
            .buttonStyle(Look(isDestructive: configuration.role == .destructive))
    }

    private struct Look: ButtonStyle {
        var isDestructive: Bool

        func makeBody(configuration: Configuration) -> some View {
            configuration.label
                .labelStyle(HeldRowLabel(tint: isDestructive ? AcornColor.rust : AcornColor.accent))
                .font(.acornBody).foregroundStyle(isDestructive ? AcornColor.rust : AcornColor.ink)
                .padding(.vertical, 6)
                .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                .contentShape(Rectangle())
                .opacity(configuration.isPressed ? 0.5 : 1)
        }
    }
}

private struct HeldRowLabel: LabelStyle {
    var tint: Color
    @ScaledMetric(relativeTo: .body) private var iconWidth: CGFloat = 24

    func makeBody(configuration: Configuration) -> some View {
        HStack(spacing: 12) {
            configuration.icon.foregroundStyle(tint).frame(width: iconWidth)
            configuration.title
        }
    }
}

private struct HeldPalette: ControlGroupStyle {
    func makeBody(configuration: Configuration) -> some View {
        HStack(spacing: 0) { configuration.content }.font(.system(.title2))
    }
}
#endif
