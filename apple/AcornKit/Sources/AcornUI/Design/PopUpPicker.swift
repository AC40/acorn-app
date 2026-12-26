import AcornBlob
import SwiftUI

extension EnvironmentValues {
    /// Inside a `SettingsRow` or a `LabeledField`: its pop-up buttons look like its other buttons.
    @Entry var popUpsAreDrawn = false
}

extension ContainerValues {
    /// In a `SettingsRow` with very large text it goes below the title.
    @Entry var isChoice = false
}

extension View {
    /// For what a `SettingsRow` shows at its end, when a pop-up stands there
    /// beside other things. A pop-up alone has this by itself.
    func holdsChoice() -> some View { containerValue(\.isChoice, true) }
}

/// An item of a menu that shows which one is chosen.
struct CheckedLabel: View {
    var title: String
    var isOn: Bool

    init(_ title: String, isOn: Bool) {
        self.title = title
        self.isOn = isOn
    }

    var body: some View {
        if isOn { Label(title, systemImage: "checkmark") } else { Text(title) }
    }
}

/// One choice from a list, in a form or a row. In a form it is the system's
/// pop-up button. In a settings row Acorn draws the button: on a phone the
/// system's cuts a long choice in the middle. On the Mac the system's keeps
/// one text size, so with another one Acorn draws it in a form too. The list
/// stays the system's menu.
struct PopUpPicker<Value: Hashable, Options: View>: View {
    var title: String
    @Binding var selection: Value
    var options: Options
    @Environment(\.popUpsAreDrawn) private var isDrawn

    init(_ title: String, selection: Binding<Value>, @ViewBuilder options: () -> Options) {
        self.title = title
        _selection = selection
        self.options = options()
    }

    var body: some View {
        #if os(macOS)
        // A row says the title itself.
        if isDrawn { drawn } else if TextScale.current == 1 { system } else { LabeledContent(title) { drawn } }
        #else
        if isDrawn { drawn } else { system }
        #endif
    }

    private var system: some View {
        Picker(title, selection: $selection) { options }
    }

    private var drawn: some View {
        ChoiceMenu(title) { system.pickerStyle(.inline).labelsHidden() } choice: {
            // The option that is chosen, as it looks in the list.
            Group(subviews: options) { all in
                if let chosen = all.first(where: { $0.containerValues.tag(for: Value.self) == selection }) { chosen } else { Text("Choose") }
            }
            .modifier(ChoiceFit())
        }
    }
}

/// The button of a pop-up that shows its choice. On its own only for a menu
/// that is more than one plain list; else `PopUpPicker`.
struct ChoiceMenu<Content: View, Choice: View>: View {
    var title: String
    @ViewBuilder var content: Content
    @ViewBuilder var choice: Choice

    init(_ title: String, @ViewBuilder content: () -> Content, @ViewBuilder choice: () -> Choice) {
        self.title = title
        self.content = content()
        self.choice = choice()
    }

    var body: some View {
        Menu { content } label: {
            HStack(spacing: 5) {
                choice.truncationMode(.middle)
                    #if os(macOS)
                    .lineLimit(1)
                    #endif
                PopUpChevron()
            }
            #if os(iOS)
            .frame(minHeight: 36).contentShape(Rectangle())
            #endif
        }
        #if os(macOS)
        .menuStyle(.button)
        .buttonStyle(.acornSecondary(small: true))
        .menuIndicator(.hidden)
        #endif
        // A long choice gets shorter, the title of the row stays whole.
        .fixedSize(horizontal: false, vertical: true)
        .accessibilityLabel { chosen in Text(title); chosen }
        .holdsChoice()
    }
}

extension ChoiceMenu where Choice == ChoiceWords {
    init(_ title: String, value: String, @ViewBuilder content: () -> Content) {
        self.init(title, content: content) { ChoiceWords(value: value) }
    }
}

/// The words of a choice.
struct ChoiceWords: View {
    var value: String
    var body: some View { Text(value).modifier(ChoiceFit()) }
}

/// A phone has no room beside the title for a long choice: it takes two lines,
/// not "As for…18 GB)". A short one stays whole on one line; the title gives way.
/// With very large text it has the row for itself, below the title.
private struct ChoiceFit: ViewModifier {
    #if os(iOS)
    @Environment(\.dynamicTypeSize) private var typeSize
    /// About fifteen letters.
    @ScaledMetric private var short: CGFloat = 120

    func body(content: Content) -> some View {
        if typeSize.isAccessibilitySize {
            content.multilineTextAlignment(.leading)
        } else {
            ShortStaysWhole(short: short) { content.lineLimit(2).multilineTextAlignment(.trailing) }
        }
    }
    #else
    func body(content: Content) -> some View { content }
    #endif
}

#if os(iOS)
/// Gives a view that is short on one line all of its width, and any other one what there is.
private struct ShortStaysWhole: Layout {
    var short: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let view = subviews.first else { return .zero }
        let whole = view.sizeThatFits(.unspecified)
        return whole.width <= short ? whole : view.sizeThatFits(proposal)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        subviews.first?.place(at: bounds.origin, proposal: ProposedViewSize(bounds.size))
    }
}
#endif
