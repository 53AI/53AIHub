# Go parameters
GOBIN = go
GOFMT = gofmt
GOLINT = golangci-lint
GOTEST = go test
GOBUILD = go build
GOCLEAN = go clean

# Binary name
BINARY_NAME = 53aihub
BINARY_UNIX = $(BINARY_NAME)_unix

# Output directory
BIN_DIR = bin

# Build flags
BUILD_FLAGS = -v

.PHONY: all build clean test test-short lint fmt static-build-saas static-build-local migrate-tool-static

# 禁止全量 go test ./...（见 AGENTS.md 测试红线）。测试必须显式指定包与用例。
all: clean fmt lint build

sbuild:
	CGO_ENABLED=0 $(GOBUILD) $(BUILD_FLAGS) -o $(BIN_DIR)/$(BINARY_NAME) -v .

# 用法：make test PKG=./controller NAME=TestXxx
test:
	@if [ -z "$(PKG)" ] || [ -z "$(NAME)" ]; then \
		echo "禁止全量测试。用法：make test PKG=<包路径> NAME=<TestName>"; \
		exit 1; \
	fi
	$(GOTEST) -run '^$(NAME)$$' $(PKG) -count=1
	$(GOBUILD) ./...

# 包级回归：跳过 testing.Short() 标记的干扰用例，仍需显式指定包
test-short:
	@if [ -z "$(PKG)" ]; then \
		echo "用法：make test-short PKG=<包路径>"; \
		exit 1; \
	fi
	$(GOTEST) -short $(PKG) -count=1 -timeout 300s

clean:
	$(GOCLEAN)
	rm -f $(BIN_DIR)/*

lint:
	$(GOLINT) run

fmt:
	$(GOFMT) -w .

# Cross compilation
build-linux:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GOBUILD) $(BUILD_FLAGS) -o $(BIN_DIR)/$(BINARY_UNIX) -v ./...

# Static build with no glibc dependency
swagger-init:
	swag init -g router/main.go --output docs/

static-build: swagger-init
	CGO_ENABLED=0 $(GOBUILD) -trimpath $(BUILD_FLAGS) -tags saas -o $(BIN_DIR)/$(BINARY_NAME) -a .

static-build-local: swagger-init
	CGO_ENABLED=0 $(GOBUILD) -trimpath $(BUILD_FLAGS) -o $(BIN_DIR)/$(BINARY_NAME) -a .

# Static build for migrate tool (no glibc dependency)
migrate-tool-static:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GOBUILD) -trimpath -ldflags '-s -w' -o ./migrate_tool ./cmd/migrate_tool
