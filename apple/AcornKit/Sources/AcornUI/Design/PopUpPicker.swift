import AcornBlob
import SwiftUI

extension EnvironmentValues {
    @Entry var popUpsAreDrawn = false
}

extension ContainerValues {
    @Entry var isChoice = false
}

extension View {
    func holdsChoice() -> some View { containerValue(\.isChoice, true) }
}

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
            Group(subviews: options) { all in
                if let chosen = all.first(where: { $0.containerValues.tag(for: Value.self) == selection }) { chosen } else { Text("Choose") }
            }
            .modifier(ChoiceFit())
        }
    }
}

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

struct ChoiceWords: View {
    var value: String
    var body: some View { Text(value).modifier(ChoiceFit()) }
}

private struct ChoiceFit: ViewModifier {
    #if os(iOS)
    @Environment(\.dynamicTypeSize) private var typeSize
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
