package workspace

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/ObstinateM/lazydev/internal/expand"
)

// SchemaName is the usual name of the file that has the schema, beside the
// workspace file.
const SchemaName = "lazydev.schema.json"

// doc describes one key: what it means, and the JSON Schema of its value.
type doc struct {
	about string
	shape map[string]any
}

// docs has the description of every key, map by map. Schema takes the keys from
// the tables of the decoder, so that it cannot accept what the loader refuses,
// and refuses to describe a key that the loader does not know.
var docs = map[string]map[string]doc{
	"workspace": {
		"name":     {"Name of the workspace, as in lazydev -w. The name of the folder by default, or of the file when it is not lazydev.yaml.", pattern(workspaceName.String())},
		"shell":    {"Prefix of every command of this workspace, such as \"mise exec --\" or \"direnv exec .\". A service can have its own.", text()},
		"include":  {"Other workspace files whose services this one uses, relative to this file. A service of an included file runs once for every workspace that includes it.", list(text())},
		"services": {"The services, by name. A name has letters, digits, dashes and underscores.", named("service")},
		"presets":  {"Named sets of modes and configs, chosen with lazydev preset <name> or up --preset.", named("preset")},
		"preset":   {"The preset that applies when nobody chose one.", text()},
		"secrets":  {"Names of variables, and of keys of set, whose values LazyDev hides: ******** takes their place everywhere it shows them, unless lazydev config or render has --reveal. What comes from ${env.NAME} is hidden without this list.", unique(text())},
	},
	"service": {
		"path":           {"Folder where the command runs, relative to this file. The folder of this file by default.", text()},
		"command":        {"Command that starts the service, run by sh -c. With an image, the arguments of the image.", text()},
		"image":          {"Docker image to run in the place of a command, such as postgres:18.", text()},
		"shell":          {"Prefix of the command, such as \"mise exec --\". \"\" for none, when the workspace has one.", text()},
		"port":           {"Port on this machine. The service is ready when it answers, and others reach it with ${name.url}, ${name.host} and ${name.port}.", portShape()},
		"container_port": {"Port inside the container of an image. The same as port by default.", portShape()},
		"data":           {"Folders of the container whose content is kept, for an image. lazydev db reset empties them.", oneOf(text(), list(text()))},
		"seed":           {"Command that fills the data of an image when it is new. It runs on this machine, once the image is ready.", ref("seed")},
		"env":            {"Variables of the process. A value can have ${name.url}, ${name.host} or ${name.port} of another service, and ${env.NAME} or ${env.NAME:-default} of the terminal that starts it.", variables()},
		"files":          {"Files that LazyDev writes in the folder of the service before it starts, and puts back as they were with lazydev files restore.", list(ref("file"))},
		"config":         {"The config that applies when nobody chose one. default by default.", text()},
		"configs":        {"Named variants of the service, chosen with lazydev config. Each one changes command, env, files, depends_on or ready.", named("config")},
		"mode":           {"Mode when nobody chose one: local, off or the name of a remote. local by default.", text()},
		"remotes":        {"Deployed instances of the service, by name. A name is a mode: lazydev mode <service> <name> uses it instead of a local run.", named("remote")},
		"type":           {"task for a command that ends, such as a migration. It is ready when it succeeds. service by default.", enum("service", task)},
		"depends_on":     {"Services that must be ready before this one starts. They start with it.", unique(text())},
		"allow_remote":   {"For a task: run it even when a service that it uses is remote. A task is skipped otherwise.", typed("boolean")},
		"infra":          {"true to show the service in the Infra tab of the terminal UI, with the images, such as an identity provider started by a command. false shows an image in the Apps tab. A task is always in the Tasks tab.", typed("boolean")},
		"ready":          {"How to know that the service is ready, in the place of its port.", ref("ready")},
		"restart":        {"on-failure starts the service again after a failure, up to 5 times. no by default.", enum("no", onFailure)},
		"on_change":      {"What a switch does when the service would receive something else: restart it, or none to leave it. restart by default, none for an image without data.", enum(restartOnChange, noneOnChange)},
	},
	"seed": {
		"command":      {"Command that fills the data, run by sh -c on this machine.", text()},
		"path":         {"Folder where it runs, relative to this file.", text()},
		"shell":        {"Prefix of the command.", text()},
		"env":          {"Variables of the command, which can use ${name.port} and the other fields.", variables()},
		"allow_remote": {"Run it even when a service that it uses is remote.", typed("boolean")},
	},
	"ready": {
		"http":    {"Path on the port, such as /health, or a full URL. Ready when it answers with a code below 400.", text()},
		"log":     {"Pattern of a line of the output, such as \"listening on\".", text()},
		"command": {"Command that ends with code 0 when the service is ready. It runs again until then.", text()},
		"timeout": {"How long to wait before the service fails, such as 30s or 2m. 2m by default.", pattern(`^([0-9]+(\.[0-9]+)?(ns|us|µs|ms|s|m|h))+$`)},
	},
	"file": {
		"target":   {"The file to write, relative to the folder of the service.", text()},
		"template": {"File that has the whole content, with ${name.url} where a value goes, relative to the folder of the service.", text()},
		"content":  {"The whole content, with ${name.url} where a value goes.", scalar()},
		"set":      {"Keys to change in the target, which keeps the rest. For json and yaml, a dotted path such as services.billing.url.", variables()},
		"format":   {"Format of the target for set, when its name does not tell: env, json or yaml.", enum("env", "json", "yaml")},
	},
	"choice": {
		"mode":   {"Mode of the service in this preset.", text()},
		"config": {"Config of the service in this preset.", text()},
	},
}

// personal is a value with ${env.NAME}, which only env and files can have: see
// decoder.personal.
var personal = map[string]any{"pattern": regexp.QuoteMeta(expand.Open + expand.Environment + ".")}

// Schema returns the JSON Schema of the workspace format, for editors and for
// agents that write the file.
func Schema() ([]byte, error) {
	tables := []struct {
		name  string
		keys  []string
		extra map[string]any
	}{
		{"workspace", keyNames(workspaceKeys), nil},
		{"service", keyNames(serviceKeys), map[string]any{"anyOf": []any{required("command"), required("image")}}},
		{"config", keyNames(configKeys), nil},
		{"seed", keyNames(seedKeys), required("command")},
		{"ready", keyNames(readyKeys), nil},
		{"file", keyNames(fileKeys), map[string]any{
			"required": []string{"target"}, "oneOf": []any{required("template"), required("content"), required("set")},
		}},
		{"choice", keyNames(choiceKeys), nil},
	}
	definitions := map[string]any{
		"preset": map[string]any{"type": "object", "propertyNames": pattern(serviceName.String()), "additionalProperties": oneOf(text(), ref("choice"))},
		"remote": map[string]any{"type": "string", "not": personal, "description": "Full address of the deployed service, such as https://billing.int.example.com."},
	}
	var missing, unknown []string
	for _, m := range tables {
		source := docs[m.name]
		if m.name == "config" {
			source = docs["service"]
		}
		properties := map[string]any{}
		for _, name := range m.keys {
			d, found := source[name]
			if !found {
				missing = append(missing, m.name+"."+name)
				continue
			}
			property := map[string]any{"description": d.about}
			maps.Copy(property, d.shape)
			properties[name] = property
		}
		if m.name != "config" {
			for name := range source {
				if !slices.Contains(m.keys, name) {
					unknown = append(unknown, m.name+"."+name)
				}
			}
		}
		object := map[string]any{"type": "object", "additionalProperties": false, "properties": properties}
		maps.Copy(object, m.extra)
		definitions[m.name] = object
	}
	if len(missing) > 0 || len(unknown) > 0 {
		slices.Sort(missing)
		slices.Sort(unknown)
		return nil, fmt.Errorf("the schema has no description for [%s], and describes keys that the parser does not know: [%s]",
			strings.Join(missing, ", "), strings.Join(unknown, ", "))
	}
	root := definitions["workspace"].(map[string]any)
	delete(definitions, "workspace")
	schema := map[string]any{
		"$schema":     "http://json-schema.org/draft-07/schema#",
		"title":       "LazyDev workspace",
		"description": "A lazydev.yaml file: the services of a workspace, how to start them, and where they run. lazydev guide explains it, lazydev validate checks a file. lazydev.local.yaml beside it has the same keys, but only those that one person changes, so this schema does not fit it.",
		"definitions": definitions,
	}
	maps.Copy(schema, root)
	return json.MarshalIndent(schema, "", "  ")
}

func keyNames[T any](keys []key[T]) []string {
	names := make([]string, len(keys))
	for i, k := range keys {
		names[i] = k.name
	}
	return names
}

func typed(name string) map[string]any { return map[string]any{"type": name} }
func text() map[string]any             { return map[string]any{"type": "string", "not": personal} }
func pattern(p string) map[string]any  { return map[string]any{"type": "string", "pattern": p} }
func ref(name string) map[string]any   { return map[string]any{"$ref": "#/definitions/" + name} }
func list(item any) map[string]any     { return map[string]any{"type": "array", "items": item} }
func required(name string) map[string]any {
	return map[string]any{"required": []string{name}}
}

func unique(item any) map[string]any {
	return map[string]any{"type": "array", "items": item, "uniqueItems": true}
}

func oneOf(shapes ...any) map[string]any { return map[string]any{"oneOf": shapes} }

func enum(values ...string) map[string]any { return map[string]any{"type": "string", "enum": values} }

func portShape() map[string]any {
	return map[string]any{"type": "integer", "minimum": 1, "maximum": 65535}
}

// scalar is a single value, which the file may write as a number or a boolean.
func scalar() map[string]any { return types("string", "number", "boolean") }

// variables have single values. In a config, null removes one.
func variables() map[string]any {
	return map[string]any{"type": "object", "additionalProperties": types("string", "number", "boolean", "null")}
}

// named is a map whose keys are names, such as services.
func named(definition string) map[string]any {
	return map[string]any{
		"type": "object", "propertyNames": pattern(serviceName.String()), "additionalProperties": ref(definition),
	}
}

func types(names ...string) map[string]any { return map[string]any{"type": names} }
