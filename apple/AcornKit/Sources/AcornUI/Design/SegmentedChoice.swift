import AcornBlob
import SwiftUI

/// A few choices side by side. It is the system's segmented control; that one
/// has one text size on the Mac, so with larger text Acorn draws its own.
struct SegmentedChoice<Value: Hashable>: View {
    var title: String
    @Binding var selection: Value
    var options: [Value]
    var name: (Value) -> String
    /// In a form: the title stands before it.
    var showsTitle: Bool
    @Environment(\.isEnabled) private var isEnabled

    init(_ title: String, selection: Binding<Value>, options: [Value], showsTitle: Bool = false, name: @escaping (Value) -> String) {
        self.showsTitle = showsTitle
        self.title = title
        _selection = selection
        self.options = options
        self.name = name
    }

    var body: some View {
        if TextScale.current == 1 {
            if showsTitle { picker.pickerStyle(.segmented) } else { picker.pickerStyle(.segmented).labelsHidden() }
        } else if showsTitle {
            VStack(alignment: .leading, spacing: 6) {
                Text(title)
                drawn
            }
        } else {
            drawn
        }
    }

    private var drawn: some View {
            HStack(spacing: 2) {
                ForEach(options, id: \.self) { option in
                    let on = option == selection
                    Button { selection = option } label: {
                        Text(name(option)).font(.acornCallout.weight(on ? .medium : .regular)).foregroundStyle(AcornColor.ink)
                            .lineLimit(1)
                            .padding(.horizontal, 10).padding(.vertical, 4)
                            .frame(maxWidth: .infinity)
                            .background(on ? AcornColor.raised : .clear, in: Capsule())
                            .contentShape(Capsule())
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(2)
            .acornPill(AcornColor.sunken)
            .opacity(isEnabled ? 1 : 0.5)
            #if os(macOS)
            .focusable()
            .onMoveCommand { move($0 == .left || $0 == .up ? -1 : 1) }
            #endif
            .accessibilityRepresentation { picker.labelsHidden() }
    }

    private var picker: some View {
        Picker(title, selection: $selection) {
            ForEach(options, id: \.self) { Text(name($0)).tag($0) }
        }
    }

    private func move(_ by: Int) {
        guard let i = options.firstIndex(of: selection), options.indices.contains(i + by) else { return }
        selection = options[i + by]
    }
}

/// A setting with a few choices side by side. On the phone the choices stand
/// under the words: beside them there is no room.
struct ChoiceRow<Value: Hashable>: View {
    var title: String
    var subtitle: String?
    @Binding var selection: Value
    var options: [Value]
    var id: String
    var name: (Value) -> String

    init(_ title: String, subtitle: String? = nil, selection: Binding<Value>, options: [Value], id: String, name: @escaping (Value) -> String) {
        self.title = title
        self.subtitle = subtitle
        _selection = selection
        self.options = options
        self.id = id
        self.name = name
    }

    var body: some View {
        #if os(macOS)
        SettingsRow(title: title, subtitle: subtitle) { choice.fixedSize() }
        #else
        VStack(alignment: .leading, spacing: Space.s) {
            Text(title).font(.acornBody).foregroundStyle(AcornColor.ink)
            choice
            if let subtitle { Text(subtitle).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true) }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .groupRow(vertical: Space.m)
        .settingsMark(title)
        #endif
    }

    private var choice: some View {
        SegmentedChoice(title, selection: $selection, options: options, name: name).accessibilityIdentifier(id)
    }
}
