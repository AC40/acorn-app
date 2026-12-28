import AcornKit
import AcornUI
import AppIntents

struct AnswerRequestIntent: AppIntent {
    static let title: LocalizedStringResource = "Answer Request"
    static let isDiscoverable = false
    static let supportedModes: IntentModes = .background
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

    func perform() async throws -> some IntentResult {
        await WidgetAnswerer().answer(request, account: account, allow: allow)
        return .result()
    }
}
