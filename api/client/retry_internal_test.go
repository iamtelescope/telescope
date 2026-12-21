package client

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	_ "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

func TestEveryMethodIsAReadOrAMutation(t *testing.T) {
	seen := 0
	protoregistry.GlobalFiles.RangeFilesByPackage("telescope.v1", func(fd protoreflect.FileDescriptor) bool {
		services := fd.Services()
		for i := range services.Len() {
			methods := services.Get(i).Methods()
			for j := range methods.Len() {
				name := string(methods.Get(j).Name())
				full := "/telescope.v1." + string(services.Get(i).Name()) + "/" + name
				seen++
				read, mutation := hasPrefix(name, readPrefixes), hasPrefix(name, mutationPrefixes)
				if read == mutation {
					t.Errorf("%s is neither a read nor a mutation, or both: classify it before the retry policy can be trusted with it", full)
				}
				if read != readOnly(full) {
					t.Errorf("%s: readOnly disagrees with its prefix", full)
				}
				if strings.HasPrefix(name, "Query") && name != "QueryLogs" && name != "QueryHistogram" && name != "QueryColumnKeys" && name != "QueryFacets" && name != "QueryScopeValues" && name != "QueryKubernetesScope" && name != "QueryKubernetesStreams" && name != "QueryDockerContainers" && name != "QueryColumnValues" {
					t.Errorf("%s: a new Query method - make sure it changes nothing before it is retried", full)
				}
			}
		}
		return true
	})
	if seen == 0 {
		t.Fatal("no telescope.v1 methods registered")
	}
}
