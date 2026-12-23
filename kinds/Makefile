SHELL := /bin/bash

include ../common.mk
include ../versions.mk

## Generate code containing DeepCopy, DeepCopyInto, and DeepCopyObject method implementations.
## Generate WebhookConfiguration, ClusterRole and CustomResourceDefinition objects.
.PHONY: generate
generate: controller-gen
	$(CONTROLLER_GEN) object:headerFile="hack/boilerplate.go.txt" paths="./..."

.PHONY: fmt
fmt: ## Run go fmt against code.
	go fmt ./...

.PHONY: vet
vet: ## Run go vet against code.
	go vet ./...

## Tool Binaries
CONTROLLER_GEN ?= $(LOCALBIN)/controller-gen

## Tool Versions
# These are now defined in ../versions.mk

.PHONY: controller-gen
controller-gen: $(CONTROLLER_GEN) ## Download controller-gen locally if necessary. If wrong version is installed, it will be overwritten.
$(CONTROLLER_GEN): $(LOCALBIN)
	test -s $(LOCALBIN)/controller-gen && $(LOCALBIN)/controller-gen --version | grep -q $(CONTROLLER_TOOLS_VERSION) || \
	{ for i in 1 2 3; do GOBIN=$(LOCALBIN) go install sigs.k8s.io/controller-tools/cmd/controller-gen@$(CONTROLLER_TOOLS_VERSION) && exit 0; \
		echo "go install controller-gen attempt $$i/3 failed, retrying in $$((i*5))s"; sleep $$((i*5)); done; exit 1; }

.PHONY: unit-tests
unit-tests:
	go test -v ./...
