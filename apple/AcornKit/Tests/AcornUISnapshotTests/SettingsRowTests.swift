#if os(macOS)
import AppKit
import SwiftUI
import Testing
@testable import AcornUI

@Suite("Little room")
@MainActor
struct SettingsRowTests {
    private func height(_ size: DynamicTypeSize, @ViewBuilder _ trailing: () -> some View) -> CGFloat {
        NSHostingView(rootView: SettingsRow(title: "Microphone", trailing: trailing).frame(width: 340).environment(\.dynamicTypeSize, size)).fittingSize.height
    }

    @Test func withVeryLargeTextAChoiceGoesBelowTheTitle() {
        let picker = PopUpPicker("Microphone", selection: .constant(0)) { Text("Automatic").tag(0) }
        #expect(height(.accessibility1) { picker } > height(.large) { picker } + 10)
        #expect(height(.accessibility1) { picker.labelsHidden().fixedSize() } > height(.large) { picker } + 10)
        let beside = HStack { Button("Play") {}; picker }.holdsChoice()
        #expect(height(.accessibility1) { beside } > height(.large) { beside } + 10)
        let toggle = Toggle("Microphone", isOn: .constant(true)).labelsHidden().toggleStyle(.switch)
        #expect(height(.accessibility1) { toggle } == height(.large) { toggle })
    }

    @Test(arguments: [[20, 40, 23, 34, 20, 86], [86, 20, 20], [30, 90, 30], [20, 20]] as [[CGFloat]])
    func theNamesOfAScaleNeverOverlap(widths: [CGFloat]) {
        for width in stride(from: CGFloat(200), through: 600, by: 20) {
            for chosen in [nil] + widths.indices.map(Optional.some) {
                let names = LevelSlider.names(widths, chosen: chosen, in: width).sorted { $0.value < $1.value }
                for (a, b) in zip(names, names.dropFirst()) {
                    #expect(a.key < b.key && a.value + widths[a.key] / 2 < b.value - widths[b.key] / 2, "\(a) and \(b) in \(width)")
                }
                for (i, middle) in names { #expect(middle >= widths[i] / 2 && middle <= width - widths[i] / 2, "step \(i) leaves the slider") }
                if let chosen { #expect(names.contains { $0.key == chosen }, "the chosen step has no name in \(width)") }
            }
        }
        #expect(LevelSlider.names(widths, chosen: 0, in: 900).count == widths.count)
    }
}
#endif
