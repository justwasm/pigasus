package convstore

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/justwasm/pigasus/atomicfile"
	"github.com/justwasm/pigasus/lsproto"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/dynamicpb"
)

var annotationsMu sync.Mutex

// annotationPath validates an id before resolving its annotation file.
func annotationPath(id string) (string, error) {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, `/\\`) {
		return "", fmt.Errorf("convstore: invalid annotation conversation id %q", id)
	}
	return filepath.Join(StoreDir(), "annotations", id+".pbtxt"), nil
}

// newAnnotations uses the same schema as the language-server annotation RPC.
func newAnnotations() (*dynamicpb.Message, error) {
	codec, err := lsproto.Shared()
	if err != nil {
		return nil, err
	}
	md, ok := codec.InputMessage("UpdateConversationAnnotations")
	if !ok {
		return nil, fmt.Errorf("convstore: annotation schema unavailable")
	}
	return dynamicpb.NewMessage(md.Fields().ByName("annotations").Message()), nil
}

// readAnnotations loads the reference-compatible pbtxt without dropping fields.
func readAnnotations(path string) (*dynamicpb.Message, error) {
	msg, err := newAnnotations()
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return msg, nil
	}
	if err != nil {
		return nil, err
	}
	if err := prototext.Unmarshal(raw, msg); err != nil {
		return nil, err
	}
	return msg, nil
}

// ReadConversationAnnotations returns persisted annotations as proto-JSON.
func ReadConversationAnnotations(id string) (json.RawMessage, error) {
	path, err := annotationPath(id)
	if err != nil {
		return nil, err
	}
	annotationsMu.Lock()
	defer annotationsMu.Unlock()
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	msg, err := readAnnotations(path)
	if err != nil {
		return nil, err
	}
	return protojson.Marshal(msg)
}

// UpdateConversationAnnotations merges or replaces annotations atomically per file.
func UpdateConversationAnnotations(ids []string, raw json.RawMessage, merge bool) error {
	patch, err := newAnnotations()
	if err != nil {
		return err
	}
	if len(raw) > 0 {
		if err := protojson.Unmarshal(raw, patch); err != nil {
			return err
		}
	}
	paths := make([]string, 0, len(ids))
	for _, id := range ids {
		path, err := annotationPath(id)
		if err != nil {
			return err
		}
		paths = append(paths, path)
	}
	annotationsMu.Lock()
	defer annotationsMu.Unlock()
	for _, path := range paths {
		msg := proto.Clone(patch)
		if merge {
			stored, err := readAnnotations(path)
			if err != nil {
				return err
			}
			proto.Merge(stored, patch)
			msg = stored
		}
		content, err := prototext.Marshal(msg)
		if err != nil {
			return err
		}
		if err := writeAnnotations(path, append(content, '\n')); err != nil {
			return err
		}
	}
	return nil
}

// writeAnnotations publishes a complete file so readers never see a partial update.
func writeAnnotations(path string, content []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return atomicfile.WriteFile(path, content, 0o600)
}
