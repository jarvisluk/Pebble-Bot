import Foundation

private func loadBundledStrings(_ resource: String) -> [String: String] {
  guard let url = Bundle.main.url(forResource: resource, withExtension: "json"),
        let data = try? Data(contentsOf: url),
        let map = try? JSONDecoder().decode([String: String].self, from: data) else {
    return [:]
  }
  return map
}

let zhStrings: [String: String] = loadBundledStrings("strings-zh")
let enStrings: [String: String] = loadBundledStrings("strings-en")
