import AcornKit
import AcornUI
import AppIntents

/// "Allow Once" and "Deny" in the "Needs You" widget. Only its buttons use it:
/// in Shortcuts it could answer a request that nobody has read.
struct AnswerRequestIntent: AppIntent {
    static let title: LocalizedStringResource = "Answer Request"
    static let isDiscoverable = false
    static let supportedModes: IntentModes = .background
    /// On the Lock Screen and in StandBy the iPhone asks to be unlocked first.
    static let authenticationPolicy = IntentAuthenticationPolicy.requiresAuthentication

    @Parameter(title: "Request") var request: String
    @Parameter(title: "Server") var account: String
    @Parameter(title: "Allow") var allow: Bool

    init() {}

    init(_ d: WidgetDecision) {
        request = d.approvalId
        account = d.account
        allow = d.allow
    }

    /// The widget draws itself again when this returns, and shows the outcome.
    func perform() async throws -> some IntentResult {
        await WidgetAnswerer().answer(request, account: account, allow: allow)
        return .result()
    }
}
