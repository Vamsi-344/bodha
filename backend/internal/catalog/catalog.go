// Package catalog loads trusted, versioned learning content.
package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
)

type Catalog struct {
	APIVersion string      `json:"apiVersion"`
	Challenges []Challenge `json:"challenges"`
}

type Challenge struct {
	ID            string   `json:"id"`
	Version       int      `json:"version"`
	Domain        string   `json:"domain"`
	Title         string   `json:"title"`
	Lesson        string   `json:"lesson"`
	Prerequisites []string `json:"prerequisites"`
}

var slug = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// Load rejects unknown fields, trailing documents, invalid references, and cycles.
func Load(r io.Reader) (Catalog, error) {
	var c Catalog
	d := json.NewDecoder(io.LimitReader(r, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return c, fmt.Errorf("decode catalog: %w", err)
	}
	var extra any
	if err := d.Decode(&extra); !errors.Is(err, io.EOF) {
		return c, errors.New("catalog must contain exactly one JSON document")
	}
	if err := c.Validate(); err != nil {
		return c, err
	}
	return c, nil
}

func (c Catalog) Validate() error {
	if c.APIVersion != "bodha.io/v1alpha1" || len(c.Challenges) == 0 {
		return errors.New("invalid catalog version or empty catalog")
	}
	byID := make(map[string]Challenge, len(c.Challenges))
	for _, ch := range c.Challenges {
		if !slug.MatchString(ch.ID) || ch.Version < 1 || (ch.Domain != "dsa" && ch.Domain != "go") || ch.Title == "" || ch.Lesson == "" {
			return fmt.Errorf("invalid challenge %q", ch.ID)
		}
		if _, ok := byID[ch.ID]; ok {
			return fmt.Errorf("duplicate challenge %q", ch.ID)
		}
		byID[ch.ID] = ch
	}
	state := make(map[string]uint8)
	var visit func(string) error
	visit = func(id string) error {
		if state[id] == 1 {
			return fmt.Errorf("prerequisite cycle at %q", id)
		}
		if state[id] == 2 {
			return nil
		}
		state[id] = 1
		ch := byID[id]
		seen := make(map[string]bool)
		for _, pre := range ch.Prerequisites {
			p, ok := byID[pre]
			if !ok || p.Domain != ch.Domain || seen[pre] {
				return fmt.Errorf("invalid prerequisite %q for %q", pre, id)
			}
			seen[pre] = true
			if err := visit(pre); err != nil {
				return err
			}
		}
		state[id] = 2
		return nil
	}
	for id := range byID {
		if err := visit(id); err != nil {
			return err
		}
	}
	return nil
}
