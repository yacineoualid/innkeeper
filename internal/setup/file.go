// SPDX-License-Identifier: AGPL-3.0-only

package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/reflect/protoreflect"

	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
)

// maxFile caps the unattended file.
const maxFile = 64 << 10

// secretFields are names people may try to put in the file; secrets come
// from their own files instead.
var secretFields = map[string]string{ //nolint:gosec // field names and flags, not credentials
	"s3_secret_key":     "--s3-secret-file",
	"secret_access_key": "--s3-secret-file",
	"secret_key":        "--s3-secret-file",
	"ai_key":            "--ai-key-file",
	"api_key":           "--ai-key-file",
	"key":               "--ai-key-file",
	"smtp_password":     "--smtp-password-file",
	"password":          "--smtp-password-file",
}

// ParseFile reads the unattended answers file (ADR-0014): YAML with the
// fields of innkeeper.setup.v1.SetupAnswers, by their names in the
// contract. Enum values may be written short, in lower case: purpose: own,
// roles: [web, mail-mx]. An unknown field is an error.
func ParseFile(data []byte) (*setupv1.SetupAnswers, error) {
	if len(data) > maxFile {
		return nil, fmt.Errorf("the file is larger than %d KiB", maxFile>>10)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); errors.Is(err, io.EOF) {
		return &setupv1.SetupAnswers{}, nil
	} else if err != nil {
		return nil, err
	}
	var more yaml.Node
	if err := dec.Decode(&more); !errors.Is(err, io.EOF) {
		return nil, errors.New("the file must hold one YAML document")
	}
	root := &doc
	if root.Kind == yaml.DocumentNode && len(root.Content) == 1 {
		root = root.Content[0]
	}
	a := &setupv1.SetupAnswers{}
	if isNull(root) {
		return a, nil
	}
	obj, err := toJSON(root, a.ProtoReflect().Descriptor(), "")
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}
	if err := protojson.Unmarshal(b, a); err != nil {
		return nil, fmt.Errorf("the answers are not valid: %w", err)
	}
	return a, nil
}

// toJSON turns a YAML mapping into the JSON form of the message md,
// checking field names and spelling out short enum values.
func toJSON(n *yaml.Node, md protoreflect.MessageDescriptor, path string) (map[string]any, error) {
	if n.Kind != yaml.MappingNode {
		return nil, nodeError(n, path, "expected a mapping of fields")
	}
	out := map[string]any{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if k.Kind != yaml.ScalarNode {
			return nil, nodeError(k, path, "expected a field name")
		}
		p := join(path, k.Value)
		fd := md.Fields().ByName(protoreflect.Name(k.Value))
		if fd == nil {
			fd = md.Fields().ByJSONName(k.Value)
		}
		switch {
		case fd == nil && secretFields[k.Value] != "":
			return nil, nodeError(k, p, "secrets do not go in this file; pass them with "+secretFields[k.Value])
		case fd == nil:
			return nil, nodeError(k, p, "unknown field")
		case path == "" && fd.Name() == "done":
			return nil, nodeError(k, p, "the wizard sets done itself")
		}
		name := string(fd.Name())
		if _, dup := out[name]; dup {
			return nil, nodeError(k, p, "the field is given twice")
		}
		if isNull(v) {
			continue
		}
		var (
			val any
			err error
		)
		if fd.IsList() {
			val, err = listValue(v, fd, p)
		} else {
			val, err = value(v, fd, p)
		}
		if err != nil {
			return nil, err
		}
		out[name] = val
	}
	return out, nil
}

func listValue(n *yaml.Node, fd protoreflect.FieldDescriptor, path string) ([]any, error) {
	if n.Kind != yaml.SequenceNode {
		return nil, nodeError(n, path, "expected a list")
	}
	out := make([]any, 0, len(n.Content))
	for i, item := range n.Content {
		v, err := value(item, fd, path+"["+strconv.Itoa(i)+"]")
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func value(n *yaml.Node, fd protoreflect.FieldDescriptor, path string) (any, error) {
	if fd.Kind() == protoreflect.MessageKind {
		return toJSON(n, fd.Message(), path)
	}
	if n.Kind != yaml.ScalarNode {
		return nil, nodeError(n, path, "expected a single value")
	}
	switch fd.Kind() {
	case protoreflect.StringKind:
		return n.Value, nil
	case protoreflect.EnumKind:
		return enumName(n, fd.Enum(), path)
	case protoreflect.Uint32Kind, protoreflect.Uint64Kind:
		if _, err := strconv.ParseUint(n.Value, 10, 64); err != nil || n.Tag != "!!int" {
			return nil, nodeError(n, path, "expected a whole number")
		}
		return json.Number(n.Value), nil
	case protoreflect.BoolKind:
		b, err := strconv.ParseBool(n.Value)
		if err != nil || n.Tag != "!!bool" {
			return nil, nodeError(n, path, "expected true or false")
		}
		return b, nil
	default:
		return nil, nodeError(n, path, "this field cannot be set in the file")
	}
}

// enumName accepts an enum value's full name, such as PURPOSE_OWN, or its
// short form, such as own; mail-mx is NODE_ROLE_MAIL_MX.
func enumName(n *yaml.Node, ed protoreflect.EnumDescriptor, path string) (string, error) {
	values := ed.Values()
	prefix := strings.TrimSuffix(string(values.ByNumber(0).Name()), "UNSPECIFIED")
	full := strings.ToUpper(strings.NewReplacer("-", "_", " ", "_").Replace(strings.TrimSpace(n.Value)))
	for _, name := range []string{full, prefix + full} {
		if v := values.ByName(protoreflect.Name(name)); v != nil && v.Number() != 0 && strings.HasPrefix(name, prefix) {
			return name, nil
		}
	}
	var allowed []string
	for i := range values.Len() {
		if v := values.Get(i); v.Number() != 0 {
			allowed = append(allowed, strings.ReplaceAll(strings.ToLower(strings.TrimPrefix(string(v.Name()), prefix)), "_", "-"))
		}
	}
	return "", nodeError(n, path, fmt.Sprintf("unknown value %q; use one of %s", n.Value, strings.Join(allowed, ", ")))
}

func isNull(n *yaml.Node) bool { return n.Kind == yaml.ScalarNode && n.Tag == "!!null" }

func join(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

func nodeError(n *yaml.Node, path, msg string) error {
	if path == "" {
		return fmt.Errorf("line %d: %s", n.Line, msg)
	}
	return fmt.Errorf("line %d: %s: %s", n.Line, path, msg)
}
