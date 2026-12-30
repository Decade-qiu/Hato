PREFIX ?= $(HOME)/.local
SKILLS_DIR ?= $(HOME)/.agents/skills

.PHONY: build test install install-skill

build:
	go build -trimpath -ldflags="-s -w" -o bin/hato ./cmd/hato

test:
	go vet ./...
	go test -race ./...

install: build
	mkdir -p "$(PREFIX)/bin"
	install -m 755 bin/hato "$(PREFIX)/bin/hato"

install-skill:
	mkdir -p "$(SKILLS_DIR)/hato-skill/agents"
	install -m 644 skills/hato-skill/SKILL.md "$(SKILLS_DIR)/hato-skill/SKILL.md"
	install -m 644 skills/hato-skill/agents/openai.yaml "$(SKILLS_DIR)/hato-skill/agents/openai.yaml"
