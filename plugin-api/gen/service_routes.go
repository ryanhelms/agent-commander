package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	serviceRouteCatalog = "plugin-api/catalog/service-routes.json"
	serviceRoutesSwift  = "Sources/AgentCommander/ServiceRoutes.generated.swift"
)

type serviceRoute struct {
	Method   string   `json:"method"`
	Path     string   `json:"path"`
	Classes  []string `json:"classes"`
	Response struct {
		Stream string `json:"stream"`
	} `json:"response"`
}

var (
	routeLiteral = regexp.MustCompile(`^[a-z0-9-]+$`)
	routeCapture = regexp.MustCompile(`^\{([a-z]+)(\.\.\.)?\}$`)
)

func generateServiceRoutes(repository string, files map[string][]byte) error {
	raw, err := os.ReadFile(filepath.Join(repository, serviceRouteCatalog))
	if err != nil {
		return err
	}
	var catalog struct {
		Routes []serviceRoute `json:"routes"`
	}
	if err := json.Unmarshal(raw, &catalog); err != nil {
		return fmt.Errorf("%s: %w", serviceRouteCatalog, err)
	}
	if catalog.Routes == nil {
		return fmt.Errorf("%s: missing routes", serviceRouteCatalog)
	}
	swift, err := writeServiceRoutes(catalog.Routes)
	if err != nil {
		return fmt.Errorf("%s: %w", serviceRouteCatalog, err)
	}
	files[serviceRoutesSwift] = swift
	return nil
}

type swiftRoute struct {
	name, path string
	parameters []string
}

func swiftOwnerRoute(route serviceRoute) (swiftRoute, error) {
	switch route.Method {
	case "GET", "POST", "PUT", "PATCH", "DELETE":
	default:
		return swiftRoute{}, fmt.Errorf("unsupported method %q", route.Method)
	}
	relative, found := strings.CutPrefix(route.Path, "/v1/")
	if !found {
		return swiftRoute{}, fmt.Errorf("path must begin with /v1/")
	}
	result := swiftRoute{}
	parts := strings.Split(relative, "/")
	names := []string{strings.ToLower(route.Method)}
	captures := map[string]bool{}
	var path strings.Builder
	path.WriteString("/v1")
	for i, segment := range parts {
		path.WriteByte('/')
		capture := routeCapture.FindStringSubmatch(segment)
		if capture == nil {
			if !routeLiteral.MatchString(segment) {
				return swiftRoute{}, fmt.Errorf("invalid path segment %q", segment)
			}
			name := segment
			if len(words(segment)) == 0 {
				name = strings.Repeat("dash-", len(segment))
			}
			names = append(names, name)
			path.WriteString(segment)
			continue
		}

		label := capture[1]
		if captures[label] {
			return swiftRoute{}, fmt.Errorf("duplicate path parameter %q", label)
		}
		captures[label] = true
		names = append(names, label)
		value := label + "Value"
		// All catalog capture labels are lowercase ASCII, including Swift keywords.
		label = "`" + label + "`"
		if capture[2] == "" {
			result.parameters = append(result.parameters, label+" "+value+": String")
			fmt.Fprintf(&path, `\(ServiceRoute.pathSegment(%s))`, value)
		} else {
			if i != len(parts)-1 {
				return swiftRoute{}, fmt.Errorf("path tail %q must be last", segment)
			}
			result.parameters = append(result.parameters, label+" "+value+": [String]")
			fmt.Fprintf(&path, `\(%s.map(ServiceRoute.pathSegment).joined(separator: "/"))`, value)
		}
	}
	result.name = caseName(strings.Join(names, "-"))
	result.path = path.String()
	return result, nil
}

func writeServiceRoutes(routes []serviceRoute) ([]byte, error) {
	var out bytes.Buffer
	fmt.Fprintln(&out, "// Code generated from plugin-api/catalog/service-routes.json by \x60make generate\x60. DO NOT EDIT.")
	out.WriteString(swiftServiceRoute)
	seen := make(map[string]string)
	for _, route := range routes {
		if !slices.Contains(route.Classes, "owner") {
			continue
		}
		pattern := route.Method + " " + route.Path
		swift, err := swiftOwnerRoute(route)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", pattern, err)
		}
		if other, exists := seen[swift.name]; exists {
			return nil, fmt.Errorf("%s and %s both generate %s", other, pattern, swift.name)
		}
		seen[swift.name] = pattern
		fmt.Fprintf(&out, "    /// %s\n", pattern)
		constructor := fmt.Sprintf(`ServiceRoute(method: %q, path: "%s", isEventStream: %t)`,
			route.Method, swift.path, route.Response.Stream == "text/event-stream")
		if len(swift.parameters) == 0 {
			fmt.Fprintf(&out, "    static let %s = %s\n\n", swift.name, constructor)
			continue
		}
		fmt.Fprintf(&out, "    static func %s(%s) -> ServiceRoute {\n        %s\n    }\n\n",
			swift.name, strings.Join(swift.parameters, ", "), constructor)
	}
	return append(bytes.TrimRight(out.Bytes(), "\n"), '\n', '}', '\n'), nil
}

const swiftServiceRoute = `
import Foundation

/// A catalog route available on the selected service's owner socket.
struct ServiceRoute: Equatable, Sendable {
    let method: String
    let path: String
    let isEventStream: Bool

    fileprivate init(method: String, path: String, isEventStream: Bool) {
        self.method = method
        self.path = path
        self.isEventStream = isEventStream
    }

    /// Appends present query values in the order supplied by the feature.
    func appendingQuery(_ items: [(String, String?)]) -> ServiceRoute {
        let query = items.compactMap { name, value in
            value.map { Self.escaped(name) + "=" + Self.escaped($0) }
        }
        guard !query.isEmpty else { return self }
        let separator = path.contains("?") ? "&" : "?"
        return ServiceRoute(method: method, path: path + separator + query.joined(separator: "&"),
                            isEventStream: isEventStream)
    }

    fileprivate static func pathSegment(_ value: String) -> String {
        // Do not let an HTTP client normalize a captured ID as a dot segment.
        if value == "." { return "%2E" }
        if value == ".." { return "%2E%2E" }
        return escaped(value)
    }

    private static let unreserved = CharacterSet(charactersIn:
        "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~")

    private static func escaped(_ value: String) -> String {
        value.addingPercentEncoding(withAllowedCharacters: unreserved) ?? ""
    }
}

enum ServiceRoutes {
`
