import SwiftUI

extension EventApp {
    var symbol: String {
        switch self {
        case .email: return "envelope"
        case .calendar: return "calendar"
        }
    }

    var addTitle: String {
        switch self {
        case .email: return String(localized: "New mail")
        case .calendar: return String(localized: "Calendar")
        }
    }
}
