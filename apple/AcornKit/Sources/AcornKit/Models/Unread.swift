import Foundation

extension Item {
    /// True for what the server counts as unread (`unreadKinds` in
    /// store/bots.go): messages to the reader, not the work in between.
    public var countsAsUnread: Bool {
        switch kind {
        case .assistantMessage, .routineNotice: data?["quiet"]?.boolValue != true
        case .botMessage, .approval, .error, .files, .signIn, .routineSuggestion: true
        default: false
        }
    }
}
