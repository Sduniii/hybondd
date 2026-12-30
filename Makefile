BINARY := hybondd
DIST_DIR := dist
PKG_NAME := hybondd-opnsense-stage1.tar.gz
PLUGIN_PKG := hybondd-opnsense-plugin.tar.gz

.PHONY: all test build-freebsd build-linux dist dist-plugin clean

all: test build-freebsd build-linux

test:
	go test -v -race ./...

build-freebsd:
	@mkdir -p $(DIST_DIR)
	CGO_ENABLED=0 GOOS=freebsd GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o $(DIST_DIR)/$(BINARY)-freebsd-amd64 ./cmd/hybondd

build-linux:
	@mkdir -p $(DIST_DIR)
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o $(DIST_DIR)/$(BINARY)-linux-amd64 ./cmd/hybondd

dist: build-freebsd
	@mkdir -p $(DIST_DIR)/stage
	cp $(DIST_DIR)/$(BINARY)-freebsd-amd64 $(DIST_DIR)/stage/$(BINARY)
	cp -r deploy/rc.d deploy/actions_hybondd.conf deploy/hybondd.json.example deploy/install-opnsense.sh $(DIST_DIR)/stage/
	tar -czf $(DIST_DIR)/$(PKG_NAME) -C $(DIST_DIR)/stage .
	rm -rf $(DIST_DIR)/stage
	@ls -lh $(DIST_DIR)/$(PKG_NAME)

dist-plugin: build-freebsd
	@mkdir -p $(DIST_DIR)/plugin-stage
	cp -r opnsense-plugin/src/* $(DIST_DIR)/plugin-stage/
	tar -czf $(DIST_DIR)/$(PLUGIN_PKG) -C $(DIST_DIR)/plugin-stage .
	rm -rf $(DIST_DIR)/plugin-stage
	@ls -lh $(DIST_DIR)/$(PLUGIN_PKG)

clean:
	rm -rf $(DIST_DIR)
