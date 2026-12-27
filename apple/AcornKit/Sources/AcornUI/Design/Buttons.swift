import AcornBlob
import AcornKit
import SwiftUI

/// The room and the shape of a button with words. iPhone: a capsule with room
/// for a thumb, as the system's own buttons. Mac: a small rounded box.
private struct ButtonRoom: ViewModifier {
    var small: Bool
    var wide: CGFloat

    #if os(iOS)
    /// A capsule, but with two lines of large text a box: a capsule cut into their corners.
    static func shape(small: Bool) -> RoundedRectangle { RoundedRectangle(cornerRadius: 26, style: .continuous) }
    func body(content: Content) -> some View {
        content.padding(.horizontal, small ? 14 : 20).padding(.vertical, small ? 7 : 12).frame(minHeight: small ? 36 : 48)
    }
    #else
    static func shape(small: Bool) -> RoundedRectangle { RoundedRectangle(cornerRadius: small ? Radius.s : Radius.m, style: .continuous) }
    func body(content: Content) -> some View {
        content.padding(.horizontal, small ? 10 : wide).padding(.vertical, small ? 5 : wide == 16 ? 9 : 8).frame(minHeight: small ? 24 : 34)
    }
    #endif
}

/// For a short button beside a long text: the words stay in one line and the
/// text gives way. Large text sizes may still wrap.
private struct KeepsOneLine: ViewModifier {
    @Environment(\.dynamicTypeSize) private var typeSize
    func body(content: Content) -> some View { content.fixedSize(horizontal: !typeSize.isAccessibilitySize, vertical: false) }
}

extension View {
    func keepsOneLine() -> some View { modifier(KeepsOneLine()) }
}

struct AcornPrimaryButtonStyle: ButtonStyle {
    var small: Bool
    /// Destroys something: red instead of the accent.
    var danger = false
    @Environment(\.isEnabled) private var isEnabled

    func makeBody(configuration: Configuration) -> some View {
        let tint = danger ? AcornColor.rust : AcornColor.accent
        configuration.label
            .font(small ? .acornCallout.weight(.semibold) : .acornBody.weight(.semibold))
            .foregroundStyle(danger ? AcornColor.onTint : AcornColor.onAccent)
            .modifier(ButtonRoom(small: small, wide: 16))
            .background(tint.opacity(isEnabled ? (configuration.isPressed ? 0.8 : 1) : 0.4), in: ButtonRoom.shape(small: small))
            .scaleEffect(configuration.isPressed ? 0.97 : 1)
            .animation(Motion.quick, value: configuration.isPressed)
            .fingerSized()
    }
}

public struct AcornSecondaryButtonStyle: ButtonStyle {
    var small: Bool
    var tint: Color?
    @Environment(\.isEnabled) private var isEnabled

    public func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(small ? .acornCallout.weight(.medium) : .acornBody.weight(.medium))
            .foregroundStyle(tint ?? AcornColor.ink)
            .modifier(ButtonRoom(small: small, wide: 14))
            .background((configuration.isPressed ? AcornColor.hairlineStrong : AcornColor.control).opacity(isEnabled ? 1 : 0.5),
                        in: ButtonRoom.shape(small: small))
            #if os(macOS)
            .overlay(ButtonRoom.shape(small: small).strokeBorder(AcornColor.hairline))
            #endif
            .opacity(isEnabled ? 1 : 0.5)
            .scaleEffect(configuration.isPressed ? 0.97 : 1)
            .animation(Motion.quick, value: configuration.isPressed)
            .fingerSized()
    }
}

struct AcornIconButtonStyle: ButtonStyle {
    var size: CGFloat
    /// With words beside the symbol (a button of an `ActionBar`): as wide as they are.
    var hugs = false
    func makeBody(configuration: Configuration) -> some View {
        IconButtonBody(configuration: configuration, size: size, hugs: hugs)
    }

    private struct IconButtonBody: View {
        var configuration: Configuration
        var size: CGFloat
        var hugs: Bool
        @State private var hovering = false
        #if os(iOS)
        private static let isTouch = true
        #else
        private static let isTouch = false
        #endif
        @Environment(\.fingerRoom) private var room

        var body: some View {
            configuration.label
                .font(hugs ? .acornCallout.weight(.medium) : .system(size: size * 0.48, weight: .medium))
                .foregroundStyle(hovering ? AcornColor.ink : AcornColor.inkSecondary)
                .padding(.horizontal, hugs ? 8 : 0)
                .frame(width: hugs ? nil : textScaled(size), height: textScaled(size))
                .background(configuration.isPressed ? AcornColor.hairlineStrong : hovering ? AcornColor.hairline : .clear,
                            in: RoundedRectangle(cornerRadius: hugs || Self.isTouch ? textScaled(size) / 2 : Radius.s, style: .continuous))
                .padding(room)
                .fingerSized()
                .onHover { hovering = $0 }
        }
    }
}

/// Shows that a row or a tile answers: a soft veil under the pointer, a
/// stronger one while it is pressed. In a group the veil keeps a small
/// distance from the edges, so its corners follow those of the group.
///
/// iPhone: a pressed row in a group (`acornGroup`) turns gray from edge to
/// edge, at once, and fades when the finger lets go.
struct RowVeil: ViewModifier {
    var isPressed = false
    var inset: CGFloat = 4
    var radius: CGFloat = Radius.m
    var isActive = true
    /// A tile has corners of its own.
    var isTile = false
    @State private var hovering = false
    @Environment(\.isEnabled) private var isEnabled

    func body(content: Content) -> some View {
        content
            #if os(iOS)
            .overlay {
                RoundedRectangle(cornerRadius: isTile ? radius : 0, style: .continuous)
                    .fill(AcornColor.hairlineStrong.opacity(isPressed ? 0.7 : 0))
                    .animation(isPressed ? nil : .easeOut(duration: 0.3), value: isPressed)
                    .padding(isTile ? 0 : min(inset, 0))
                    .allowsHitTesting(false)
            }
            #else
            .overlay {
                RoundedRectangle(cornerRadius: radius, style: .continuous)
                    .fill(isPressed ? AcornColor.hairline : hovering && isEnabled && isActive ? AcornColor.hairline.opacity(0.5) : .clear)
                    .padding(inset)
                    .allowsHitTesting(false)
            }
            #endif
            .onHover { hovering = $0 }
    }
}

/// A whole row or tile that is a button.
struct AcornRowButtonStyle: ButtonStyle {
    var inset: CGFloat = 4
    var radius: CGFloat = Radius.m
    var isTile = false
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .contentShape(Rectangle())
            .modifier(RowVeil(isPressed: configuration.isPressed, inset: inset, radius: radius, isTile: isTile))
    }
}

/// A word or two in the text that do something: "Show All", "Make Lead".
struct AcornLinkButtonStyle: ButtonStyle {
    var font: Font
    var tint: Color
    func makeBody(configuration: Configuration) -> some View { LinkBody(configuration: configuration, font: font, tint: tint) }

    private struct LinkBody: View {
        var configuration: Configuration
        var font: Font
        var tint: Color
        @State private var hovering = false
        @Environment(\.isEnabled) private var isEnabled

        var body: some View {
            configuration.label
                .font(font.weight(.medium)).foregroundStyle(tint)
                // Quiet's accent is almost the colour of the text.
                .underline(AcornTheme.current == .quiet, color: tint.opacity(0.45))
                .opacity(!isEnabled ? 0.5 : configuration.isPressed ? 0.55 : hovering ? 0.78 : 1)
                .fingerSized(room: 10)
                .onHover { hovering = $0 }
        }
    }
}

extension ButtonStyle where Self == AcornRowButtonStyle {
    static var acornRow: AcornRowButtonStyle { AcornRowButtonStyle() }
    static func acornRow(inset: CGFloat) -> AcornRowButtonStyle { AcornRowButtonStyle(inset: inset) }
    /// A box with corners of its own; the veil covers all of it.
    static func acornTile(_ radius: CGFloat) -> AcornRowButtonStyle { AcornRowButtonStyle(inset: 0, radius: radius, isTile: true) }
}

extension ButtonStyle where Self == AcornLinkButtonStyle {
    static var acornLink: AcornLinkButtonStyle { acornLink() }
    static func acornLink(_ font: Font = .acornCaption, tint: Color = AcornColor.accent) -> AcornLinkButtonStyle { AcornLinkButtonStyle(font: font, tint: tint) }
}

extension ButtonStyle where Self == AcornPrimaryButtonStyle {
    static var acornPrimary: AcornPrimaryButtonStyle { AcornPrimaryButtonStyle(small: false) }
    static func acornPrimary(small: Bool = false, danger: Bool = false) -> AcornPrimaryButtonStyle { AcornPrimaryButtonStyle(small: small, danger: danger) }
}

extension ButtonStyle where Self == AcornSecondaryButtonStyle {
    static var acornSecondary: AcornSecondaryButtonStyle { AcornSecondaryButtonStyle(small: false, tint: nil) }
    public static func acornSecondary(small: Bool = false, tint: Color? = nil) -> AcornSecondaryButtonStyle { AcornSecondaryButtonStyle(small: small, tint: tint) }
}

extension ButtonStyle where Self == AcornIconButtonStyle {
    static func acornIcon(size: CGFloat = 28) -> AcornIconButtonStyle { AcornIconButtonStyle(size: size) }
    /// A symbol with words, in an `ActionBar`.
    static var acornBar: AcornIconButtonStyle { AcornIconButtonStyle(size: 24, hugs: true) }
}
