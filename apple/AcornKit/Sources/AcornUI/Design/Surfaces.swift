import SwiftUI

// The surfaces of Acorn. Every box, bar, menu and pill in the app is one of
// these three; no screen draws its own background, border or shadow.
// `DesignSystemTests` fails when one does.
//
//   .acornFloating(in:)   over other content: menus, bars, the message field,
//                         toasts. What is under it blurs.
//   .acornSurface(…)      in the page: cards, groups, fields.
//   .acornPill(…)         in the page: chips and badges.
//
// `ActionBar` is the one small bar of buttons (on a message, on selected text).

extension View {
    /// Something that floats over content. The content under it is blurred,
    /// never readable through it. It brings its own border and shadow.
    ///
    /// iPhone: the system's glass. Mac: the system's blur under the theme's
    /// raised colour; glass there turns a flat grey over a light page, in
    /// every theme.
    /// - tint: a fill colour for a main button (Send); nil for all else.
    @ViewBuilder
    func acornFloating(in shape: some InsettableShape, tint: Color? = nil, interactive: Bool = false) -> some View {
        #if os(macOS)
        background {
            shape.fill(.ultraThinMaterial.shadow(.drop(color: .black.opacity(0.14), radius: 10, y: 4)))
            shape.fill(tint ?? AcornColor.floatingTint)
        }
        .overlay(shape.strokeBorder(AcornColor.hairlineStrong).allowsHitTesting(false))
        #else
        modifier(FloatingGlass(shape: shape, tint: tint, interactive: interactive))
        #endif
    }

    /// The same, as a rounded box.
    func acornFloating(radius: CGFloat = Radius.l) -> some View {
        acornFloating(in: RoundedRectangle(cornerRadius: radius, style: .continuous))
    }

    /// A box in the page: fill and hairline border.
    func acornSurface(_ fill: Color = AcornColor.surface, radius: CGFloat = Radius.card, stroke: Color = AcornColor.hairline,
                             lineWidth: CGFloat = 1, dash: [CGFloat] = []) -> some View {
        background(fill, in: RoundedRectangle(cornerRadius: radius, style: .continuous))
            .acornOutline(radius: radius, stroke: stroke, lineWidth: lineWidth, dash: dash)
    }

    /// A card that asks the user for something: an approval, a sign-in, a
    /// suggested routine. One solid ground in every theme, also in Glass, where
    /// `surface` lets the window through. Its symbol says what it is about, not
    /// its border. A box in it is `acornWell`.
    func acornRequest() -> some View {
        padding(12).acornSurface(AcornColor.request, stroke: AcornColor.hairlineStrong)
    }

    /// A box in a card, with what a request is about: the same step darker (or
    /// lighter) than its card in every theme.
    func acornWell(radius: CGFloat = Radius.m, stroke: Color = .clear) -> some View {
        acornSurface(AcornColor.control, radius: radius, stroke: stroke)
    }

    /// Content with its own background (a picture, a table) cut to the box's shape, with its border.
    func acornClipped(radius: CGFloat = Radius.card, stroke: Color = AcornColor.hairline) -> some View {
        clipShape(RoundedRectangle(cornerRadius: radius, style: .continuous)).acornOutline(radius: radius, stroke: stroke)
    }

    /// Only the border: a choice that is on, a drop target.
    func acornOutline(radius: CGFloat = Radius.card, stroke: Color = AcornColor.hairline, lineWidth: CGFloat = 1, dash: [CGFloat] = []) -> some View {
        overlay(RoundedRectangle(cornerRadius: radius, style: .continuous)
            .strokeBorder(stroke, style: StrokeStyle(lineWidth: lineWidth, dash: dash)).allowsHitTesting(false))
    }

    /// A pill in the page: fill and hairline border.
    func acornPill(_ fill: Color = AcornColor.surface, stroke: Color = AcornColor.hairline) -> some View {
        background(fill, in: Capsule())
            .overlay(Capsule().strokeBorder(stroke).allowsHitTesting(false))
    }
}

/// The theme's page with nothing behind it to see: the lock screen, the share
/// sheet and the widgets. A see-through theme gets a solid ground under it.
public struct SolidPage: View {
    public init() {}
    public var body: some View {
        ZStack {
            if AcornTheme.current.isTranslucent { Color(light: .rgb(0xF4F6F9), dark: .rgb(0x17191D)) }
            AcornColor.canvas
        }
    }
}

/// A small floating bar of buttons that belongs to what is under it: the
/// actions of a message, the actions of selected text. Its buttons use
/// `.acornIcon` or `.acornBar`.
struct ActionBar<Content: View>: View {
    static var height: CGFloat { textScaled(30) }
    @ViewBuilder var content: Content

    var body: some View {
        HStack(spacing: 1) { content }
            .padding(.horizontal, 3)
            .frame(height: Self.height)
            .acornFloating(in: Capsule())
            .fixedSize()
    }
}

/// The line between two groups of an `ActionBar`.
struct ActionBarDivider: View {
    var body: some View {
        Rectangle().fill(AcornColor.hairlineStrong).frame(width: 1, height: 14).padding(.horizontal, 3)
    }
}

#if os(macOS)
extension View {
    /// The details at the right of the window, made like the system's
    /// sidebar at the left: a pane of glass set in from the window's edges,
    /// with the sidebar's corners. Its content scrolls inside the pane.
    func acornSidePane() -> some View { modifier(SidePane()) }
}

private struct SidePane: ViewModifier {
    /// The system sidebar's distance from the window's edges, and its corner.
    static let inset: CGFloat = 8
    static let radius: CGFloat = 18
    private var shape: RoundedRectangle { RoundedRectangle(cornerRadius: Self.radius, style: .continuous) }

    func body(content: Content) -> some View {
        content
            .safeAreaPadding([.horizontal, .bottom], Self.inset)
            .mask { shape.padding(Self.inset).ignoresSafeArea() }
            .background {
                shape.fill(AcornColor.paneLift).glassEffect(.regular, in: shape)
                    .padding(Self.inset).ignoresSafeArea()
            }
            // The column itself looks like the thread beside it.
            .background { AcornColor.canvas.ignoresSafeArea() }
    }
}
#endif

#if os(iOS)
extension View {
    /// Text that stands on the page itself gets the page's colour under it
    /// while its long-press menu lifts it: without, what lies behind showed
    /// between its lines.
    @ViewBuilder func acornLiftGround(_ shows: Bool = true) -> some View {
        let shape = RoundedRectangle(cornerRadius: Radius.l, style: .continuous).inset(by: -8)
        if shows { background(AcornColor.canvas, in: shape).contentShape(.contextMenuPreview, shape) } else { self }
    }
}

/// Floating things that stand together, as one piece of glass. The glass tells
/// what is in it whether it is light or dark itself. A message field with more
/// than one line stayed light when the system turned dark (one line did not),
/// with the buttons beside it and the keyboard. So the app's own scheme is
/// taken from outside the glass.
struct FloatingGroup<Content: View>: View {
    var spacing: CGFloat
    @ViewBuilder var content: Content
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        GlassEffectContainer(spacing: spacing) { content.environment(\.colorScheme, scheme) }
    }
}

/// Glass over a picture or a dark block turns dark by itself, in a light
/// theme too, and flips the colours of what is on it: the message field was
/// grey with white, or black, text. So the content keeps the app's own scheme
/// and gets the theme's floating colour under it.
private struct FloatingGlass<S: InsettableShape>: ViewModifier {
    var shape: S
    var tint: Color?
    var interactive: Bool
    @Environment(\.colorScheme) private var scheme

    func body(content: Content) -> some View {
        content
            .background { if tint == nil { shape.fill(AcornColor.floatingTint).allowsHitTesting(false) } }
            .environment(\.colorScheme, scheme)
            .glassEffect(.regular.tint(tint).interactive(interactive), in: shape)
    }
}
#endif
