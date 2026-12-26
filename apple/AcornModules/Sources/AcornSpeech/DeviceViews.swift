import SwiftUI
#if os(iOS)
import AVKit
#endif

/// The microphones or speakers to choose from: "Automatic" and each device.
/// Put it in a `Menu`, or use it as a picker in a settings row.
public struct AudioDeviceChoices: View {
    private let direction: AudioDirection
    private let devices: AudioDevices

    public init(_ direction: AudioDirection, devices: AudioDevices = .shared) {
        self.direction = direction
        self.devices = devices
    }

    public static func title(_ d: AudioDirection) -> String { d == .input ? String(localized: "Microphone") : String(localized: "Speaker (audio device)", defaultValue: "Speaker") }

    public var body: some View {
        let list = devices.devices(direction)
        let now = devices.resolution(direction)
        let choice = devices.choice(direction)
        Picker(Self.title(direction), selection: Binding(get: { now.device?.id ?? choice?.id ?? "" }, set: { id in
            devices.choose(list.first { $0.id == id }, direction)
        })) {
            Text(automatic).tag("")
            ForEach(list) { d in Text(d.name).tag(d.id) }
            if now == .missing, let choice { Text("\(choice.name) (not connected)").tag(choice.id) }
        }
        .accessibilityIdentifier("audio.\(direction.rawValue)")
    }

    private var automatic: String {
        devices.system(direction).map { String(localized: "Automatic · \($0.name)") } ?? String(localized: "Automatic")
    }

    /// What is chosen, in the words of the list.
    public static func chosen(_ d: AudioDirection, _ devices: AudioDevices) -> String {
        guard let choice = devices.choice(d) else { return String(localized: "Automatic") }
        return devices.resolution(d).device?.name ?? String(localized: "\(choice.name) (not connected)")
    }
}

/// Both lists in one menu, for a call.
public struct AudioDeviceMenu<Label: View>: View {
    private let devices: AudioDevices
    private let label: Label

    public init(devices: AudioDevices = .shared, @ViewBuilder label: () -> Label) {
        self.devices = devices
        self.label = label()
    }

    public var body: some View {
        Menu {
            AudioDeviceChoices(.input, devices: devices).pickerStyle(.inline)
            AudioDeviceChoices(.output, devices: devices).pickerStyle(.inline)
        } label: { label }
        .menuIndicator(.hidden)
        .help("Microphone and speaker")
        .accessibilityLabel("Microphone and speaker")
        .accessibilityValue("\(devices.usedName(.input)), \(devices.usedName(.output))")
        .accessibilityIdentifier("audio.menu")
    }
}

#if os(iOS)
/// The system's own list of speakers (AirPlay, Bluetooth, HomePod).
public struct AudioRoutePicker: UIViewRepresentable {
    private let tint: UIColor
    public init(tint: Color) { self.tint = UIColor(tint) }
    public func makeUIView(context: Context) -> AVRoutePickerView {
        let v = AVRoutePickerView()
        v.prioritizesVideoDevices = false
        v.accessibilityLabel = String(localized: "Other speakers")
        return v
    }
    public func updateUIView(_ v: AVRoutePickerView, context: Context) {
        v.tintColor = tint
        v.activeTintColor = tint
    }
}
#endif
