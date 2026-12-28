import AcornKit
import SwiftUI
#if canImport(UIKit)
import UIKit
#else
import AppKit
#endif

enum Speak {
    @MainActor static func now(_ text: String, urgent: Bool = false) {
        guard !text.isEmpty, isOn else { return }
        var words = AttributedString(text)
        words.accessibilitySpeechAnnouncementPriority = urgent ? .high : .default
        AccessibilityNotification.Announcement(words).post()
    }

    @MainActor static func now(_ a: Announcement) { now(a.text, urgent: a.isUrgent) }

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

nonisolated public enum AcornContrast {
    nonisolated(unsafe) public static var forced: Bool?
}

extension View {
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

    func readsAsButton(_ action: @escaping () -> Void) -> some View {
        accessibilityElement(children: .combine)
            .accessibilityAddTraits(.isButton)
            .accessibilityAction(.default, action)
    }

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
    func spokenAsOneSwitch() -> some View {
        #if os(macOS)
        accessibilityElement(children: .combine)
        #else
        self
        #endif
    }
}

nonisolated struct FingerArea: Shape {
    static let side: CGFloat = 44
    var room: CGFloat = 0
    func path(in rect: CGRect) -> Path {
        Path(rect.insetBy(dx: min(-room, (rect.width - Self.side) / 2), dy: min(-room, (rect.height - Self.side) / 2)))
    }
}

extension EnvironmentValues {
    @Entry var fingerRoom: CGFloat = 0
}

extension View {
    func fingerSized(room: CGFloat = 0) -> some View {
        #if os(iOS)
        contentShape([.interaction, .accessibility], FingerArea(room: room))
        #else
        contentShape(Rectangle())
        #endif
    }

    func fingerMenu() -> some View {
        #if os(iOS)
        environment(\.fingerRoom, 9).padding(-9)
        #else
        self
        #endif
    }

    func fingerRoom(vertical: CGFloat) -> some View {
        #if os(iOS)
        padding(.vertical, vertical)
        #else
        self
        #endif
    }

    func typesWhenTapped(_ focus: FocusState<Bool>.Binding) -> some View {
        #if os(iOS)
        contentShape(FingerArea()).onTapGesture { focus.wrappedValue = true }
        #else
        self
        #endif
    }
}
