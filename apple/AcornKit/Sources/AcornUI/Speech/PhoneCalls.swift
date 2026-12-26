import SwiftUI

/// Calls with a bot as calls of the phone, a choice of this device.
public enum PhoneCalls {
    static let key = "acorn.voice.phoneCalls"

    /// Apps may not use the phone's calls in mainland China.
    static func isOffered(in region: Locale.Region?) -> Bool {
        #if os(iOS)
        region != .chinaMainland
        #else
        false
        #endif
    }

    static var isOffered: Bool { isOffered(in: Locale.current.region) }

    public static func isOn(_ defaults: UserDefaults = .standard) -> Bool {
        isOffered && defaults.object(forKey: key) as? Bool ?? true
    }
}

struct PhoneCallsRow: View {
    @AppStorage(PhoneCalls.key) private var isOn = true

    var body: some View {
        RowDivider()
        SettingsRow(title: String(localized: "Show as phone calls"), subtitle: String(localized: "Mute and end a call on the Lock Screen or your headphones. A real phone call puts it on hold.")) {
            Toggle("Show as phone calls", isOn: $isOn)
                .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                .accessibilityIdentifier("settings.voice.phoneCalls")
        }
    }
}
