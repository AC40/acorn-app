import AcornKit
import SwiftUI
#if canImport(UIKit)
import UIKit
#else
import AppKit
#endif

/// Says something through VoiceOver. Does nothing when it is off.
enum Speak {
    @MainActor static func now(_ text: String, urgent: Bool = false) {
        guard !text.isEmpty, isOn else { return }
        var words = AttributedString(text)
        words.accessibilitySpeechAnnouncementPriority = urgent ? .high : .default
        AccessibilityNotification.Announcement(words).post()
    }

    @MainActor static func now(_ a: Announcement) { now(a.text, urgent: a.isUrgent) }

    /// The words of a server's hint without its Markdown.
    @MainActor static func now(_ e: AcornError) {
        now([e.message, e.hint.map(PlainText.fromMarkdown)].compactMap { $0 }.joined(separator: " "), urgent: true)
    }

    @MainActor static var isOn: Bool {
        #if canImport(UIKit)
        UIAccessibility.isVoiceOverRunning
        #else
        NSWorkspace.shared.isVoiceOverEnabled
        #endif
    }
}

/// Increase Contrast (System Settings › Accessibility › Display). The palette
/// asks when a colour is resolved, so a change shows at once.
nonisolated public enum AcornContrast {
    /// Fixed for tests and pictures; nil follows the system.
    nonisolated(unsafe) public static var forced: Bool?
}

extension View {
    /// A row that is not a `Button`, because it holds controls of its own:
    /// a click, Return or Space opens it, and Tab reaches it when keyboard
    /// navigation is on (System Settings › Keyboard), as with any button.
    func opens(inset: CGFloat = 4, _ action: @escaping () -> Void) -> some View {
        #if os(iOS)
        modifier(OpensOnTap(action: action))
        #else
        contentShape(Rectangle())
            .modifier(RowVeil(inset: inset))
            .onTapGesture(perform: action)
            .focusable(interactions: .activate)
            .onKeyPress(keys: [.return, .space]) { _ in action(); return .handled }
        #endif
    }

    /// The words of such a row, as one button for VoiceOver.
    func readsAsButton(_ action: @escaping () -> Void) -> some View {
        accessibilityElement(children: .combine)
            .accessibilityAddTraits(.isButton)
            .accessibilityAction(.default, action)
    }

    /// One message for VoiceOver: a group that says who wrote it and when,
    /// with the text, code and buttons inside.
    func readsAsMessage(from name: String, at date: Date) -> some View {
        accessibilityElement(children: .contain)
            .accessibilityLabel("\(name), \(date.formatted(date: .omitted, time: .shortened))")
    }
}

#if os(iOS)
/// The row answers a tap with the gray of a pressed row. (A gesture that sees
/// the finger go down would keep the page from scrolling.)
private struct OpensOnTap: ViewModifier {
    var action: () -> Void
    @State private var pressed = false

    func body(content: Content) -> some View {
        content
            .contentShape(Rectangle())
            .modifier(RowVeil(isPressed: pressed))
            .onTapGesture {
                pressed = true
                action()
                Task {
                    try? await Task.sleep(for: .milliseconds(120))
                    pressed = false
                }
            }
    }
}
#endif

extension View {
    /// For a switch with its text beside it. On the Mac the two are two stops
    /// for VoiceOver, and the second one says only "1" or "0".
    func spokenAsOneSwitch() -> some View {
        #if os(macOS)
        accessibilityElement(children: .combine)
        #else
        self
        #endif
    }
}

/// A finger needs 44 points. What is drawn smaller takes the taps around it,
/// too; nothing moves, and nothing looks different.
nonisolated struct FingerArea: Shape {
    static let side: CGFloat = 44
    /// At least this much on each side: for a word without a box.
    var room: CGFloat = 0
    func path(in rect: CGRect) -> Path {
        Path(rect.insetBy(dx: min(-room, (rect.width - Self.side) / 2), dy: min(-room, (rect.height - Self.side) / 2)))
    }
}

extension EnvironmentValues {
    /// Empty space an icon button adds around what it draws, see `fingerMenu`.
    @Entry var fingerRoom: CGFloat = 0
}

extension View {
    /// For the label of a button: all of it answers, and on the iPhone at
    /// least 44 × 44 points.
    func fingerSized(room: CGFloat = 0) -> some View {
        #if os(iOS)
        contentShape([.interaction, .accessibility], FingerArea(room: room))
        #else
        contentShape(Rectangle())
        #endif
    }

    /// For a `Menu` with an icon button's style. The system's menu answers only
    /// inside its own frame, so on the iPhone the frame grows, and the space
    /// it takes stays the same.
    func fingerMenu() -> some View {
        #if os(iOS)
        environment(\.fingerRoom, 9).padding(-9)
        #else
        self
        #endif
    }

    /// Room for a finger in the label of another menu; the menu itself gets
    /// the same with a minus.
    func fingerRoom(vertical: CGFloat) -> some View {
        #if os(iOS)
        padding(.vertical, vertical)
        #else
        self
        #endif
    }

    /// For the box around a text field: a tap beside the line of text starts
    /// typing, too. The Mac's pointer hits the line itself.
    func typesWhenTapped(_ focus: FocusState<Bool>.Binding) -> some View {
        #if os(iOS)
        contentShape(FingerArea()).onTapGesture { focus.wrappedValue = true }
        #else
        self
        #endif
    }
}
