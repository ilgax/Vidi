import Foundation

enum NativeAPIError: LocalizedError {
    case malformedURL
    case invalidResponse
    case unexpectedStatus(Int)

    var errorDescription: String? {
        switch self {
        case .malformedURL: return "The managed server URL cannot form a native API URL."
        case .invalidResponse: return "The native API returned an invalid response."
        case .unexpectedStatus(let status): return "The native API returned HTTP \(status)."
        }
    }
}

struct NativeAPIClient: Sendable {
    private let serverURL: URL
    private let credential: String
    private let session: URLSession

    init(configuration: ManagedConfiguration, credentialStore: any NativeCredentialStoring, session: URLSession = .shared) throws {
        try ManagedConfigurationReader.refreshCredential(in: credentialStore, configuration: configuration)
        guard let credential = try credentialStore.read(), credential == configuration.nativeCredential else {
            throw ManagedConfigurationError.invalid("native_credential")
        }
        self.serverURL = configuration.serverURL
        self.credential = credential
        self.session = session
    }

    func fetchPolicy() async throws -> NativePolicy {
        let request = try authorizedRequest(path: "api/native/ios/policy", method: "GET")
        let data = try await perform(request)
        return try JSONDecoder.nativeAPI().decode(NativeAPIEnvelope<NativePolicy>.self, from: data).data
    }

    func reportStatus(_ report: NativeClientStatusReport) async throws {
        let body = try JSONEncoder().encode(report)
        let request = try authorizedRequest(path: "api/native/ios/status", method: "POST", body: body)
        _ = try await perform(request)
    }

    func acknowledge(policyRevision: Int) async throws {
        let body = try JSONEncoder().encode(NativePolicyAck(revision: policyRevision))
        let request = try authorizedRequest(path: "api/native/ios/policy/ack", method: "POST", body: body)
        _ = try await perform(request)
    }

    private func authorizedRequest(path: String, method: String, body: Data? = nil) throws -> URLRequest {
        let url = serverURL.appendingPathComponent(path)
        guard url.scheme == "https", url.host != nil else { throw NativeAPIError.malformedURL }
        var request = URLRequest(url: url)
        request.httpMethod = method
        request.setValue("Bearer \(credential)", forHTTPHeaderField: "Authorization")
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        if body != nil { request.setValue("application/json", forHTTPHeaderField: "Content-Type") }
        request.httpBody = body
        return request
    }

    private func perform(_ request: URLRequest) async throws -> Data {
        let (data, response) = try await session.data(for: request)
        guard let http = response as? HTTPURLResponse else { throw NativeAPIError.invalidResponse }
        guard (200..<300).contains(http.statusCode) else { throw NativeAPIError.unexpectedStatus(http.statusCode) }
        return data
    }
}
