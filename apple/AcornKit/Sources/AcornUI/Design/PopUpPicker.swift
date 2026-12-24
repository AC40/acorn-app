import AcornBlob
import SwiftUI

extension EnvironmentValues {
    /// Inside a `SettingsRow`: its pop-up buttons look like its other buttons.
    @Entry var popUpsAreDrawn = false
}

/// One choice from a list, in a form or a row. In a form it is the system's
/// pop-up button. On the Mac that one keeps one text size, so with another
/// text size, and in a settings row, Acorn draws the button; the list stays
/// the system's menu.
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
        if TextScale.current == 1, !isDrawn { system } else { drawn }
        #else
        system
        #endif
    }

    private var system: some View {
        Picker(title, selection: $selection) { options }
    }

    #if os(macOS)
    private var drawn: some View {
        LabeledContent(title) {
            Menu {
                system.pickerStyle(.inline).labelsHidden()
            } label: {
                HStack(spacing: 5) {
                    // The option that is chosen, as it looks in the list.
                    Group(subviews: options) { all in
                        if let chosen = all.first(where: { $0.containerValues.tag(for: Value.self) == selection }) { chosen } else { Text("Choose") }
                    }
                    .lineLimit(1).truncationMode(.middle)
                    PopUpChevron()
                }
            }
            .menuStyle(.button)
            .buttonStyle(.acornSecondary(small: true))
            .menuIndicator(.hidden)
            .accessibilityLabel(title)
        }
    }
    #endif
}
