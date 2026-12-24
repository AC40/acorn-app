@preconcurrency import Contacts
import Foundation

/// The system's contacts.
public actor SystemContacts: ContactSource {
    private let store = CNContactStore()
    public init() {}

    private static let keys: [String] = [
        CNContactGivenNameKey, CNContactMiddleNameKey, CNContactFamilyNameKey, CNContactNicknameKey, CNContactOrganizationNameKey,
        CNContactJobTitleKey, CNContactPhoneNumbersKey, CNContactEmailAddressesKey, CNContactTypeKey,
    ]
    private static let allKeys = keys + [CNContactPostalAddressesKey, CNContactUrlAddressesKey, CNContactRelationsKey, CNContactBirthdayKey]

    private static func descriptors(_ keys: [String]) -> [any CNKeyDescriptor] {
        keys.map { $0 as any CNKeyDescriptor } + [CNContactFormatter.descriptorForRequiredKeys(for: .fullName)]
    }

    public func contacts() throws -> [ContactRecord] {
        var out: [ContactRecord] = []
        let request = CNContactFetchRequest(keysToFetch: Self.descriptors(Self.keys))
        let me = meId
        try store.enumerateContacts(with: request) { c, stop in
            out.append(Self.record(c, me: me))
            if Task.isCancelled { stop.pointee = true }
        }
        return out
    }

    public func contact(_ id: String) throws -> ContactRecord? {
        guard let c = try find(id, Self.allKeys) else { return nil }
        return Self.record(c, me: meId)
    }

    private var meId: String? {
        #if os(macOS)
        (try? store.unifiedMeContactWithKeys(toFetch: []))?.identifier
        #else
        nil
        #endif
    }

    private func find(_ id: String, _ keys: [String]) throws -> CNContact? {
        do { return try store.unifiedContact(withIdentifier: id, keysToFetch: Self.descriptors(keys)) } catch let e as CNError where e.code == .recordDoesNotExist { return nil }
    }

    private static func label(_ raw: String?) -> String {
        guard let raw, !raw.isEmpty else { return "" }
        return CNLabeledValue<NSString>.localizedString(forLabel: raw)
    }

    private static func record(_ c: CNContact, me: String?) -> ContactRecord {
        let full = CNContactFormatter.string(from: c, style: .fullName) ?? ""
        var r = ContactRecord(id: c.identifier, name: full.isEmpty ? c.organizationName : full)
        r.nickname = c.nickname
        r.organization = c.organizationName
        r.jobTitle = c.jobTitle
        r.phones = c.phoneNumbers.map { Labeled(label: label($0.label), value: $0.value.stringValue) }
        r.emails = c.emailAddresses.map { Labeled(label: label($0.label), value: $0.value as String) }
        r.isTheUser = c.identifier == me
        if c.isKeyAvailable(CNContactPostalAddressesKey) {
            r.addresses = c.postalAddresses.map {
                Labeled(label: label($0.label), value: CNPostalAddressFormatter.string(from: $0.value, style: .mailingAddress).replacingOccurrences(of: "\n", with: ", "))
            }
        }
        if c.isKeyAvailable(CNContactUrlAddressesKey) { r.urls = c.urlAddresses.map { Labeled(label: label($0.label), value: $0.value as String) } }
        if c.isKeyAvailable(CNContactRelationsKey) { r.related = c.contactRelations.map { Labeled(label: label($0.label), value: $0.value.name) } }
        if c.isKeyAvailable(CNContactBirthdayKey), let b = c.birthday, let m = b.month, let d = b.day {
            // A birthday without a year is "--03-04", as in vCards.
            r.birthday = b.year.map { Day(year: $0, month: m, day: d).description } ?? String(format: "--%02d-%02d", m, d)
        }
        return r
    }

    // MARK: Changing

    private static func systemLabel(_ s: String) -> String? {
        switch s.lowercased() {
        case "": nil
        case "home": CNLabelHome
        case "work": CNLabelWork
        case "school": CNLabelSchool
        case "mobile": CNLabelPhoneNumberMobile
        case "iphone": CNLabelPhoneNumberiPhone
        case "main": CNLabelPhoneNumberMain
        case "other": CNLabelOther
        default: s
        }
    }

    private static func apply(_ d: ContactDraft, to c: CNMutableContact) throws {
        if let v = d.givenName { c.givenName = v }
        if let v = d.familyName { c.familyName = v }
        if let v = d.organization { c.organizationName = v }
        if let v = d.jobTitle { c.jobTitle = v }
        if let v = d.phones { c.phoneNumbers = v.map { CNLabeledValue(label: systemLabel($0.label), value: CNPhoneNumber(stringValue: $0.value)) } }
        if let v = d.emails { c.emailAddresses = v.map { CNLabeledValue(label: systemLabel($0.label), value: $0.value as NSString) } }
        if let v = d.birthday {
            if v.isEmpty { c.birthday = nil } else if let day = Day(v) {
                c.birthday = DateComponents(calendar: Calendar(identifier: .gregorian), year: day.year, month: day.month, day: day.day)
            } else {
                let p = v.split(separator: "-").compactMap { Int($0) }
                guard v.hasPrefix("--"), p.count == 2 else { throw AppleDataError(.invalid, "birthday is not a day.") }
                c.birthday = DateComponents(calendar: Calendar(identifier: .gregorian), month: p[0], day: p[1])
            }
        }
    }

    public func create(_ d: ContactDraft) throws -> ContactRecord {
        let c = CNMutableContact()
        try Self.apply(d, to: c)
        let request = CNSaveRequest()
        request.add(c, toContainerWithIdentifier: nil)
        try store.execute(request)
        return try contact(c.identifier) ?? Self.record(c, me: nil)
    }

    public func update(_ id: String, _ d: ContactDraft) throws -> ContactRecord {
        guard let old = try find(id, Self.allKeys), let c = old.mutableCopy() as? CNMutableContact else { throw AppleDataError(.notFound) }
        try Self.apply(d, to: c)
        let request = CNSaveRequest()
        request.update(c)
        try store.execute(request)
        return try contact(id) ?? Self.record(c, me: nil)
    }
}
