package detect

import (
	"reflect"
	"testing"
)

func TestDetectsEveryStack(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"rust-ws/Cargo.toml":                        "[workspace]\nmembers = [\"core\"]\n",
		"rust-ws/core/Cargo.toml":                   "[package]\nname = \"pay-core\"\nversion = \"0.1.0\"\n",
		"rust-ws/target/debug/Cargo.toml":           "[package]\nname = \"junk\"\n", // build output
		"dotnet/Shop.sln":                           "Microsoft Visual Studio Solution File",
		"dotnet/src/Shop/Shop.csproj":               "<Project/>",
		"dotnet/tests/Shop.Tests/Shop.Tests.csproj": `<Project><ItemGroup><PackageReference Include="xunit" /><PackageReference Include="coverlet.collector" /></ItemGroup></Project>`,
		"lone/Api.csproj":                           "<Project><PackageReference Include=\"NUnit\"/></Project>",
		"swift-app/Package.swift":                   "// swift-tools-version:5.9",
		"engine/CMakeLists.txt":                     "project(engine)\nenable_testing()\nfind_package(GTest)\nadd_test(NAME t COMMAND t)\n",
		"engine/src/CMakeLists.txt":                 "add_library(core x.cpp)\n",
		"elixir_app/mix.exs":                        "defmodule App.MixProject do end",
		"mobile/pubspec.yaml":                       "name: mobile\ndependencies:\n  flutter:\n    sdk: flutter\n",
		"dartlib/pubspec.yaml":                      "name: dartlib\n",
		"scala-svc/build.sbt":                       "name := \"svc\"",
		"kotlin-svc/build.gradle.kts":               "plugins { kotlin(\"jvm\") }",
		"ruby-mini/Gemfile":                         "gem 'minitest'",
	}
	for rel, body := range files {
		write(t, root, rel, body)
	}
	ws, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Project{}
	for _, p := range ws.Projects {
		got[p.Path] = p
	}
	want := map[string]struct{ name, stack, cmd string }{
		"rust-ws":      {"rust-ws", Rust, "cargo test"},
		"rust-ws/core": {"pay-core", Rust, "cargo test"},
		"dotnet":       {"Shop", DotNet, "dotnet test"},
		"lone":         {"Api", DotNet, "dotnet test"},
		"swift-app":    {"swift-app", Swift, "swift test"},
		"engine":       {"engine", CPP, "ctest --test-dir build"},
		"elixir_app":   {"elixir_app", Elixir, "mix test"},
		"mobile":       {"mobile", Dart, "flutter test"},
		"dartlib":      {"dartlib", Dart, "dart test"},
		"scala-svc":    {"scala-svc", Scala, "sbt test"},
		"kotlin-svc":   {"kotlin-svc", Java, "./gradlew test"},
		"ruby-mini":    {"ruby-mini", Ruby, "bundle exec rake test"},
	}
	if len(got) != len(want) {
		t.Errorf("projects: %v", ws.Projects)
	}
	for path, w := range want {
		p, ok := got[path]
		if !ok || p.Name != w.name || p.Stack != w.stack || p.TestCmd != w.cmd {
			t.Errorf("%s: got %+v, want %+v", path, p, w)
		}
	}
	if !reflect.DeepEqual(got["dotnet"].Frameworks, []string{"xunit", "coverlet"}) {
		t.Errorf(".NET frameworks from the test project: %v", got["dotnet"].Frameworks)
	}
	if !reflect.DeepEqual(got["engine"].Frameworks, []string{"gtest", "ctest"}) {
		t.Errorf("C++ frameworks: %v", got["engine"].Frameworks)
	}
}
