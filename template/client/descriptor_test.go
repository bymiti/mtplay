package client

import (
	"context"
	"encoding/base64"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/bufbuild/protocompile"
	"github.com/tiennm99dev/mtplay/pkg/pb"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/types/descriptorpb"
)

// embeddedDesc matches the serialized FileDescriptorProto that protoc-gen-es
// embeds in the generated module.
var embeddedDesc = regexp.MustCompile(`fileDesc\("([A-Za-z0-9+/=_-]+)"`)

// The browser client and the Go server are generated from proto/game.proto
// at different times. If the .proto is edited and either side is not
// regenerated, they disagree on the wire, so the generated JS and the
// generated Go must each describe exactly the schema in proto/game.proto.
func TestGeneratedCodeMatchesProto(t *testing.T) {
	want := protoSchema(t)
	for _, side := range []struct {
		name, fix string
		desc      *descriptorpb.FileDescriptorProto
	}{
		{"src/gen/game_pb.js", "`npm run proto` in template/client", jsSchema(t)},
		{"pkg/pb", "the Go code, as the root README says", protodesc.ToFileDescriptorProto(pb.File_game_proto)},
	} {
		normalize(side.desc)
		if !proto.Equal(want, side.desc) {
			t.Errorf("%s does not match proto/game.proto: regenerate it (%s).\ndiffering: %v",
				side.name, side.fix, differing(want, side.desc))
		}
	}
}

// protoSchema compiles proto/game.proto.
func protoSchema(t *testing.T) *descriptorpb.FileDescriptorProto {
	t.Helper()
	c := protocompile.Compiler{Resolver: &protocompile.SourceResolver{ImportPaths: []string{"../../proto"}}}
	files, err := c.Compile(context.Background(), "game.proto")
	if err != nil {
		t.Fatalf("compile proto/game.proto: %v", err)
	}
	fd := protodesc.ToFileDescriptorProto(files[0])
	normalize(fd)
	return fd
}

// jsSchema decodes the descriptor embedded in the generated JS module.
func jsSchema(t *testing.T) *descriptorpb.FileDescriptorProto {
	t.Helper()
	src, err := os.ReadFile("src/gen/game_pb.js")
	if err != nil {
		t.Fatal(err)
	}
	m := embeddedDesc.FindSubmatch(src)
	if m == nil {
		t.Fatal("src/gen/game_pb.js: no embedded fileDesc")
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(string(m[1]), "="))
	if err != nil {
		t.Fatalf("decode embedded descriptor: %v", err)
	}
	js := &descriptorpb.FileDescriptorProto{}
	if err := proto.Unmarshal(raw, js); err != nil {
		t.Fatalf("parse embedded descriptor: %v", err)
	}
	return js
}

// differing names every message, nested message and enum that is missing
// from one side or differs, by full name. When those all match it names
// the file-level fields that differ, so a real difference is never reported
// as an empty list.
func differing(a, b *descriptorpb.FileDescriptorProto) []string {
	am, bm := map[string]proto.Message{}, map[string]proto.Message{}
	collect(a.GetPackage(), a.GetMessageType(), a.GetEnumType(), am)
	collect(b.GetPackage(), b.GetMessageType(), b.GetEnumType(), bm)
	var names []string
	for name, m := range am {
		if other, ok := bm[name]; !ok || !proto.Equal(shallow(m), shallow(other)) {
			names = append(names, name)
		}
	}
	for name := range bm {
		if _, ok := am[name]; !ok {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		fa, fb := fileLevel(a), fileLevel(b)
		if !proto.Equal(fa, fb) {
			names = append(names, "file options or header: "+fa.String()+" vs "+fb.String())
		}
	}
	sort.Strings(names)
	return names
}

// collect adds every message and enum under prefix to out, nested ones too.
func collect(prefix string, msgs []*descriptorpb.DescriptorProto, enums []*descriptorpb.EnumDescriptorProto, out map[string]proto.Message) {
	for _, e := range enums {
		out[prefix+"."+e.GetName()] = e
	}
	for _, m := range msgs {
		name := prefix + "." + m.GetName()
		out[name] = m
		collect(name, m.GetNestedType(), m.GetEnumType(), out)
	}
}

// shallow drops a message's nested types and enums, which collect lists on
// their own, so a difference is reported only where it is.
func shallow(m proto.Message) proto.Message {
	d, ok := m.(*descriptorpb.DescriptorProto)
	if !ok {
		return m
	}
	c := proto.Clone(d).(*descriptorpb.DescriptorProto)
	c.NestedType, c.EnumType = nil, nil
	return c
}

// fileLevel is a file descriptor without its messages and enums.
func fileLevel(f *descriptorpb.FileDescriptorProto) *descriptorpb.FileDescriptorProto {
	c := proto.Clone(f).(*descriptorpb.FileDescriptorProto)
	c.MessageType, c.EnumType = nil, nil
	return c
}

// normalize drops what protoc-gen-es leaves out of the embedded descriptor:
// source info and JSON names it can derive from the field names.
func normalize(f *descriptorpb.FileDescriptorProto) {
	f.SourceCodeInfo = nil
	for _, m := range f.GetMessageType() {
		clearJSONNames(m)
	}
}

func clearJSONNames(m *descriptorpb.DescriptorProto) {
	for _, fd := range m.GetField() {
		fd.JsonName = nil
	}
	for _, n := range m.GetNestedType() {
		clearJSONNames(n)
	}
}
