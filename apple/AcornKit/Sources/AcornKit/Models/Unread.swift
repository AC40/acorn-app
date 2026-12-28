import Foundation

extension Item {
    public var countsAsUnread: Bool {
        switch kind {
        case .assistantMessage, .routineNotice: data?["quiet"]?.boolValue != true
        case .botMessage, .approval, .error, .files, .signIn, .routineSuggestion: true
        default: false
        }
    }
}
