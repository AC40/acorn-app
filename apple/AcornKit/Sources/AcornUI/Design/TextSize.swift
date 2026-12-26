import AcornBlob
import SwiftUI

extension TextScale {
    /// Sets the text size of the whole app; threads keep their place.
    @MainActor static func choose(_ percent: Int) {
        #if os(macOS)
        ReadingPlace.keep()
        #endif
        UserDefaults.standard.set(percent, forKey: key)
    }
}

extension AppModel {
    /// ⌘+, ⌘− and ⌘0: one step larger or smaller, 0 for the normal size.
    @discardableResult
    func changeTextSize(by delta: Int) -> Bool {
        let now = TextScale.stored
        guard let next = delta == 0 ? 100 : TextScale.step(from: now, by: delta) else {
            notice = Notice(text: delta > 0 ? String(localized: "This is the largest text size") : String(localized: "This is the smallest text size"), symbol: "textformat.size")
            return true
        }
        if next != now {
            TextScale.choose(next)
        }
        notice = Notice(text: next == 100 ? String(localized: "Normal text size") : String(localized: "Text size: \(next)%"), symbol: "textformat.size")
        return true
    }
}

#if os(macOS)
/// Settings › Appearance: the text size of the whole app, with a sample.
struct TextSizeRow: View {
    @AppStorage(TextScale.key) private var percent = 100

    private var steps: [Int] { TextScale.steps }
    private var index: Int { steps.firstIndex(of: TextScale.valid(percent)) ?? 2 }

    var body: some View {
        SettingsRow(title: String(localized: "Text size"), subtitle: "\(steps[index])%. \(AppAction.textLarger.hint(String(localized: "Larger"))), \(AppAction.textSmaller.hint(String(localized: "smaller"))), \(AppAction.textNormal.hint(String(localized: "normal"))).") {
            HStack(spacing: 8) {
                Button { TextScale.choose(steps[index - 1]) } label: { Image(systemName: "textformat.size.smaller") }
                    .buttonStyle(.acornIcon(size: 26)).disabled(index == 0)
                    .accessibilityLabel("Smaller text")
                HStack(spacing: 4) {
                    ForEach(steps, id: \.self) { step in
                        Button { TextScale.choose(step) } label: {
                            Capsule().fill(step <= steps[index] ? AcornColor.accent : AcornColor.hairlineStrong)
                                .frame(width: 5, height: 8 + CGFloat(steps.firstIndex(of: step) ?? 0) * 2)
                                .frame(width: 11, height: 24)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .help("\(step)%")
                    }
                }
                .accessibilityHidden(true)
                Button { TextScale.choose(steps[index + 1]) } label: { Image(systemName: "textformat.size.larger") }
                    .buttonStyle(.acornIcon(size: 26)).disabled(index == steps.count - 1)
                    .accessibilityLabel("Larger text")
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityValue("\(steps[index]) per cent")
        .accessibilityIdentifier("settings.textSize")
    }
}
#endif
