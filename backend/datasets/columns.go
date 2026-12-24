package datasets

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Column is one column in a dataset's yaml, the single place a dataset's published columns are defined
type Column struct {
	Name string
	Type string `yaml:"type"`
	Edit string `yaml:"edit"`
	// set to false for sensitive columns, so flags on them never become public github issues
	PublicIssues *bool `yaml:"public_issues"`
}

// IsMultiValue reports whether the column holds a list of values
func (c Column) IsMultiValue() bool {
	return c.Type == "string[]"
}

// IsListOnly reports whether the column's values must come from its pre-selected list
func (c Column) IsListOnly() bool {
	return c.Edit == "dropdown" || c.Edit == "multi_select"
}

// AllowsPublicIssues reports whether flags on the column may become public github issues
func (c Column) AllowsPublicIssues() bool {
	return c.PublicIssues == nil || *c.PublicIssues
}

// ReadColumns parses a dataset yaml keeping column order, which a plain map would lose
func ReadColumns(path string) ([]Column, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s: expected a mapping of column names to settings", path)
	}

	// mapping nodes alternate key, value
	root := doc.Content[0]
	var columns []Column
	for i := 0; i+1 < len(root.Content); i += 2 {
		col := Column{Name: root.Content[i].Value}
		if err := root.Content[i+1].Decode(&col); err != nil {
			return nil, fmt.Errorf("%s: column %s: %w", path, col.Name, err)
		}
		columns = append(columns, col)
	}

	if len(columns) == 0 {
		return nil, fmt.Errorf("%s: no columns defined", path)
	}
	return columns, nil
}
