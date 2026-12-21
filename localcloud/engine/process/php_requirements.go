package process

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

type phpPlatform struct {
	Version    string            `json:"version"`
	Extensions map[string]string `json:"extensions"`
}

type composerRequirements struct {
	Require  map[string]string `json:"require"`
	Conflict map[string]string `json:"conflict"`
}

func readPHPJSON(root, name string, dst any) error {
	r, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer r.Close()
	f, err := r.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("%s must be a regular file", name)
	}
	data, err := io.ReadAll(io.LimitReader(f, 4*1024*1024+1))
	if err != nil {
		return err
	}
	if len(data) > 4*1024*1024 {
		return fmt.Errorf("%s exceeds 4 MiB", name)
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("invalid %s: %w", name, err)
	}
	return nil
}

func checkPHPRequirements(ctx context.Context, p *PreparedFrankenPHP, req FrankenPHPRequest) error {
	manifest := composerRequirements{}
	err := readPHPJSON(req.ServiceRoot, "composer.json", &manifest)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if req.Laravel && err != nil {
		return fmt.Errorf("Laravel requires composer.json and prepared dependencies")
	}
	all := []composerRequirements{manifest}
	var lock struct {
		Packages []composerRequirements `json:"packages"`
		Platform map[string]string      `json:"platform"`
	}
	err = readPHPJSON(req.ServiceRoot, "composer.lock", &lock)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if len(manifest.Require) > 0 && err != nil {
		return fmt.Errorf("prepare composer.lock and install production dependencies using a compatible PHP CLI and Composer")
	}
	all = append(all, composerRequirements{Require: lock.Platform})
	all = append(all, lock.Packages...)
	if len(all) > 10000 {
		return fmt.Errorf("Composer dependency count exceeds 10000")
	}
	// This engine-owned script does not load repository code or Composer plugins.
	script := `<?php $e=[]; foreach(get_loaded_extensions() as $n) {$e[strtolower($n)]=phpversion($n) ?: "0.0.0";} echo json_encode(["version"=>PHP_VERSION,"extensions"=>$e], JSON_THROW_ON_ERROR);`
	path := filepath.Join(p.RunDir, "platform.php")
	if err := os.WriteFile(path, []byte(script), 0600); err != nil {
		return err
	}
	output, err := frankenPHPProbe(ctx, p, "php-cli", path)
	if err != nil {
		return fmt.Errorf("PHP platform probe failed: %w", err)
	}
	var platform phpPlatform
	if err := json.Unmarshal([]byte(output), &platform); err != nil {
		return fmt.Errorf("PHP platform probe returned invalid metadata")
	}
	for _, requirements := range all {
		for _, group := range []struct {
			values   map[string]string
			conflict bool
		}{{requirements.Require, false}, {requirements.Conflict, true}} {
			for name, constraint := range group.values {
				version := ""
				switch {
				case name == "php":
					version = platform.Version
				case strings.HasPrefix(name, "ext-"):
					version = platform.Extensions[strings.TrimPrefix(name, "ext-")]
				case strings.HasPrefix(name, "lib-") || strings.HasPrefix(name, "php-"):
					return fmt.Errorf("unsupported PHP platform requirement %s; explicitly correct the requirement before hosting", name)
				default:
					continue
				}
				if version == "" {
					if group.conflict {
						continue
					}
					return fmt.Errorf("required PHP extension %s is missing; select a compatible runtime", name)
				}
				ok, err := phpConstraintMatches(version, constraint)
				if err != nil {
					return fmt.Errorf("unsupported %s constraint %q: %w", name, constraint, err)
				}
				if ok == group.conflict {
					return fmt.Errorf("PHP runtime %s %s does not satisfy %q; select a compatible runtime", name, version, constraint)
				}
			}
		}
	}
	return nil
}

var phpVersionPattern = regexp.MustCompile(`^(\d+)(?:\.(\d+))?(?:\.(\d+))?$`)
var phpTermPattern = regexp.MustCompile(`^(>=|<=|!=|==|>|<|=|\^|~)?(\d+(?:\.\d+){0,2})$`)

func phpVersionNumber(v string) (int64, int, error) {
	m := phpVersionPattern.FindStringSubmatch(v)
	if m == nil {
		return 0, 0, fmt.Errorf("only stable numeric versions are supported")
	}
	var n int64
	parts := 0
	for _, part := range m[1:] {
		n *= 10000
		if part != "" {
			i, err := strconv.ParseInt(part, 10, 32)
			if err != nil || i >= 10000 {
				return 0, 0, fmt.Errorf("invalid version")
			}
			n += i
			parts++
		}
	}
	return n, parts, nil
}

// A deliberately bounded Composer subset: stable numeric comparisons, caret,
// tilde, wildcard, hyphen ranges, AND and OR. Reject aliases, dev/stability flags and ambiguous
// forms instead of guessing. Parse every branch even when an earlier OR matches.
func phpConstraintMatches(version, constraint string) (bool, error) {
	actual, _, versionErr := phpVersionNumber(version)
	if len(constraint) > 512 {
		return false, fmt.Errorf("constraint too long")
	}
	matched := false
	for branch := range strings.SplitSeq(strings.ReplaceAll(constraint, "||", "|"), "|") {
		terms := strings.Fields(branch)
		if len(terms) == 3 && terms[1] == "-" {
			lower, _, lowErr := phpVersionNumber(terms[0])
			upper, parts, highErr := phpVersionNumber(terms[2])
			if lowErr != nil || highErr != nil {
				return false, fmt.Errorf("invalid hyphen range")
			}
			switch parts {
			case 1:
				upper += 100000000 - 1
			case 2:
				upper += 10000 - 1
			}
			matched = matched || versionErr == nil && actual >= lower && actual <= upper
			continue
		}
		terms = strings.Fields(strings.ReplaceAll(branch, ",", " "))
		if len(terms) == 0 {
			return false, fmt.Errorf("empty constraint")
		}
		ok := true
		for _, term := range terms {
			if term == "*" {
				continue
			}
			ok = ok && versionErr == nil
			if strings.HasSuffix(term, ".*") {
				base := strings.TrimSuffix(term, ".*")
				v, parts, err := phpVersionNumber(base)
				if err != nil || parts > 2 {
					return false, fmt.Errorf("unsupported wildcard")
				}
				span := int64(10000)
				if parts == 1 {
					span = 100000000
				}
				ok = ok && actual >= v && actual < v+span
				continue
			}
			m := phpTermPattern.FindStringSubmatch(term)
			if m == nil {
				return false, fmt.Errorf("unsupported syntax")
			}
			v, parts, err := phpVersionNumber(m[2])
			if err != nil {
				return false, err
			}
			switch m[1] {
			case "", "=", "==":
				ok = ok && actual == v
			case "!=":
				ok = ok && actual != v
			case ">=":
				ok = ok && actual >= v
			case "<=":
				ok = ok && actual <= v
			case ">":
				ok = ok && actual > v
			case "<":
				ok = ok && actual < v
			case "^", "~":
				span := int64(100000000)
				if m[1] == "~" && parts == 3 {
					span = 10000
				}
				if m[1] == "^" && v < 100000000 {
					span = 10000
					if v < 10000 {
						span = 1
					}
				}
				upper := (v/span + 1) * span
				ok = ok && actual >= v && actual < upper
			}
		}
		matched = matched || ok
	}
	if !matched && versionErr != nil {
		return false, versionErr
	}
	return matched, nil
}
