# Ref: https://www.digitalocean.com/community/tutorials/using-ldflags-to-set-version-information-for-go-applications

# Detect Windows cmd.exe vs a POSIX shell (Linux/macOS or Windows with sh.exe on PATH).
# On Windows, GNU Make sets $(SHELL) to "sh.exe" by default even when sh.exe is
# absent and Make falls back to cmd.exe, so probe %ComSpec% expansion directly.
override IS_CMD :=
ifeq ($(OS),Windows_NT)
	BINARY_NAME=pvtr.exe
ifneq ($(findstring cmd.exe,$(subst CMD.EXE,cmd.exe,$(shell echo %ComSpec%))),)
	override IS_CMD := 1
endif
else
	BINARY_NAME=pvtr
endif

ifdef IS_CMD
	BASH_USABLE := $(shell bash -c "command -v go >/dev/null 2>&1" >NUL 2>&1 && echo yes)
	GIT_COMMIT := $(shell git rev-parse --short HEAD 2>NUL)
	BUILT_AT := $(shell powershell -NoProfile -Command "(Get-Date).ToString('yyyy-MM-ddTHH:mm:sszzz')" 2>NUL)
	BUILD_VERSION := $(shell powershell -NoProfile -Command "((git describe --tags --match 'v*.*.*' 2>$$null) -join '') -replace '[^A-Za-z0-9._+-]', ''" 2>NUL)
	BUILD_TARGET = @set "GOOS=$(1)" && set "GOARCH=$(2)" && go build -o $(3)
else
	BASH_USABLE := $(shell bash -c "command -v go >/dev/null 2>&1" >/dev/null 2>&1 && echo yes)
	GIT_COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null)
	BUILT_AT := $(shell date +%FT%T%z 2>/dev/null)
	BUILD_VERSION := $(shell git describe --tags --match 'v*.*.*' 2>/dev/null | LC_ALL=C tr -cd 'A-Za-z0-9._+-')
	BUILD_TARGET = @GOOS=$(1) GOARCH=$(2) go build -o $(3)
endif

BUILD_FLAGS=$(strip $(if $(GIT_COMMIT),-X 'main.GitCommitHash=$(GIT_COMMIT)') $(if $(BUILT_AT),-X 'main.BuiltAt=$(BUILT_AT)') $(if $(BUILD_VERSION),-X 'main.Version=$(BUILD_VERSION)'))
BUILD_WIN_AMD64=$(call BUILD_TARGET,windows,amd64,pvtr-windows-amd64.exe)
BUILD_WIN_ARM64=$(call BUILD_TARGET,windows,arm64,pvtr-windows-arm64.exe)
BUILD_LINUX_AMD64=$(call BUILD_TARGET,linux,amd64,pvtr-linux-amd64)
BUILD_LINUX_ARM64=$(call BUILD_TARGET,linux,arm64,pvtr-linux-arm64)
BUILD_MAC_AMD64=$(call BUILD_TARGET,darwin,amd64,pvtr-darwin-amd64)
BUILD_MAC_ARM64=$(call BUILD_TARGET,darwin,arm64,pvtr-darwin-arm64)

.PHONY: build docs test test-race test-e2e testcov release binary tidy test-cov clean release-candidate release-nix release-nix-amd64 release-nix-arm64 release-win release-win-amd64 release-win-arm64 release-mac release-mac-amd64 release-mac-arm64 todo

# Order pipeline phases via recursive $(MAKE) so `make -j` cannot start
# tests before tidy or compilation before tests pass (GNU Make 3.81 compatible).
build:
	@$(MAKE) tidy
	@$(MAKE) test
	@$(MAKE) binary

testcov:
	@$(MAKE) test
	@$(MAKE) test-cov

release:
	@$(MAKE) tidy
	@$(MAKE) test
	@$(MAKE) release-nix release-win release-mac

binary:
	@echo "  >  Building binary ..."
	go build -o $(BINARY_NAME) -ldflags="$(BUILD_FLAGS)"

test:
	@echo "  >  Validating code ..."
ifeq ($(BASH_USABLE),)
	@echo "  >  usable bash with go on PATH not found; skipping script tests (Go tests still run)"
else
ifndef PVTR_IN_MAKEFILE_TEST
	@bash ./test/makefile_test.sh
endif
	@bash ./test/install_test.sh
	@bash ./test/update_formula_test.sh
	@bash ./test/integration_token_test.sh
endif
	@go vet ./...
	@go test ./...

test-race:
	@echo "  >  Running tests with race detector ..."
	@go test -race ./...

# Needs PVTR_E2E_TEMPLATES set to a plugin-generator-templates checkout; see
# docs/e2e-test.md. Without it the test is skipped.
test-e2e:
	@echo "  >  Running the local plugin end to end test ..."
	@go test -count=1 -v ./test/e2e/

# Regenerates docs/cli, manpages and completions from pvtr's commands. make
# test fails while any is out of date, so run this after changing a command.
docs:
	@echo "  >  Writing the command reference, man pages and completions ..."
	@go run ./internal/docgen/gendocs -out docs/cli -man manpages -completions completions

tidy:
	@echo "  >  Tidying go.mod ..."
	@go mod tidy

clean:
	@echo "  >  Cleaning build artifacts ..."
ifdef IS_CMD
	@del /Q /F pvtr pvtr.exe pvtr-windows-amd64.exe pvtr-windows-arm64.exe pvtr-linux-amd64 pvtr-linux-arm64 pvtr-darwin-amd64 pvtr-darwin-arm64 coverage.out 2>NUL
else
	@rm -f pvtr pvtr.exe pvtr-windows-amd64.exe pvtr-windows-arm64.exe pvtr-linux-amd64 pvtr-linux-arm64 pvtr-darwin-amd64 pvtr-darwin-arm64 coverage.out
endif

test-cov:
	@echo "Running tests and generating coverage output ..."
	@go test ./... -coverprofile coverage.out -covermode count
ifeq ($(BASH_USABLE),)
ifdef IS_CMD
	@go tool cover -func=coverage.out | findstr "total:"
else
	@echo "Current test coverage : $$(go tool cover -func=coverage.out | grep total | grep -Eo '[0-9]+\.[0-9]+') %"
endif
	@echo "  >  usable bash with go on PATH not found; skipping coverage threshold gate"
else
	@bash ./test/coverage.sh coverage.out $(or $(TESTCOVERAGE_THRESHOLD),80)
endif

release-candidate:
	@$(MAKE) tidy
	@$(MAKE) test
	@echo "  >  Building release candidate for Linux (amd64)..."
	$(BUILD_LINUX_AMD64) -ldflags="$(BUILD_FLAGS) -X 'main.VersionPostfix=nix-rc'"
	@echo "  >  Building release candidate for Linux (arm64)..."
	$(BUILD_LINUX_ARM64) -ldflags="$(BUILD_FLAGS) -X 'main.VersionPostfix=nix-rc'"
	@echo "  >  Building release candidate for Windows (amd64)..."
	$(BUILD_WIN_AMD64) -ldflags="$(BUILD_FLAGS) -X 'main.VersionPostfix=win-rc'"
	@echo "  >  Building release candidate for Windows (arm64)..."
	$(BUILD_WIN_ARM64) -ldflags="$(BUILD_FLAGS) -X 'main.VersionPostfix=win-rc'"
	@echo "  >  Building release candidate for Darwin (amd64)..."
	$(BUILD_MAC_AMD64) -ldflags="$(BUILD_FLAGS) -X 'main.VersionPostfix=darwin-rc'"
	@echo "  >  Building release candidate for Darwin (arm64)..."
	$(BUILD_MAC_ARM64) -ldflags="$(BUILD_FLAGS) -X 'main.VersionPostfix=darwin-rc'"

release-nix: release-nix-amd64 release-nix-arm64

release-nix-amd64:
	@echo "  >  Building release for Linux (amd64)..."
	$(BUILD_LINUX_AMD64) -ldflags="$(BUILD_FLAGS) -X 'main.VersionPostfix=linux'"

release-nix-arm64:
	@echo "  >  Building release for Linux (arm64)..."
	$(BUILD_LINUX_ARM64) -ldflags="$(BUILD_FLAGS) -X 'main.VersionPostfix=linux'"

release-win: release-win-amd64 release-win-arm64

release-win-amd64:
	@echo "  >  Building release for Windows (amd64)..."
	$(BUILD_WIN_AMD64) -ldflags="$(BUILD_FLAGS) -X 'main.VersionPostfix=windows'"

release-win-arm64:
	@echo "  >  Building release for Windows (arm64)..."
	$(BUILD_WIN_ARM64) -ldflags="$(BUILD_FLAGS) -X 'main.VersionPostfix=windows'"

release-mac: release-mac-amd64 release-mac-arm64

release-mac-amd64:
	@echo "  >  Building release for Darwin (amd64)..."
	$(BUILD_MAC_AMD64) -ldflags="$(BUILD_FLAGS) -X 'main.VersionPostfix=darwin'"

release-mac-arm64:
	@echo "  >  Building release for Darwin (arm64)..."
	$(BUILD_MAC_ARM64) -ldflags="$(BUILD_FLAGS) -X 'main.VersionPostfix=darwin'"

todo:
	@read -p "Write your todo here: " TODO; \
	echo "- [ ] $$TODO" >> TODO.md
