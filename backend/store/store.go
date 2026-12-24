// Package store holds the schema and models shared by the server and the command line tools.
package store

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"drafty3/datasets"
)

//go:embed dataset.sql
var datasetSchema string

//go:embed users.sql
var usersSchema string

// timestamps are stored as UTC text with milliseconds so they sort correctly and match the schema defaults
const timeLayout = "2006-01-02T15:04:05.000Z"

// Stamp formats a time the way the db stores it
func Stamp(t time.Time) string {
	return t.UTC().Format(timeLayout)
}

// ParseStamp reads a time stored by Stamp or a schema default
func ParseStamp(s string) (time.Time, error) {
	return time.Parse(timeLayout, s)
}

// DSN makes concurrent requests wait for SQLite's single writer instead of failing with "database is
// locked": a busy timeout, WAL so readers don't block the writer, and transactions that take the write
// lock up front so two that both read first can't block each other's upgrade to a write
func DSN(path string) string {
	return path + "?_busy_timeout=5000&_txlock=immediate&_journal_mode=WAL&_foreign_keys=on"
}

func open(path, schema string) (*gorm.DB, error) {
	db, err := gorm.Open(sqlite.Open(DSN(path)), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	if err := db.Exec(schema).Error; err != nil {
		return nil, fmt.Errorf("apply schema to %s: %w", path, err)
	}
	return db, nil
}

// OpenDataset opens a dataset db, creating its tables if needed
func OpenDataset(path string) (*gorm.DB, error) {
	db, err := open(path, datasetSchema)
	if err != nil {
		return nil, err
	}
	if err := addFlagReviewer(db); err != nil {
		return nil, fmt.Errorf("update schema of %s: %w", path, err)
	}
	return db, nil
}

// addFlagReviewer adds Flag.reviewer to a db made before it existed. The schema's CREATE TABLE IF NOT
// EXISTS leaves an existing table as it was
func addFlagReviewer(db *gorm.DB) error {
	var n int64
	if err := db.Raw(`SELECT count(*) FROM pragma_table_info('Flag') WHERE name = 'reviewer'`).Scan(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	err := db.Exec(`ALTER TABLE Flag ADD COLUMN reviewer TEXT CHECK (reviewer IN ('human', 'ai', 'either'))`).Error
	// another process opening the same db may have added it first
	if err != nil && strings.Contains(err.Error(), "duplicate column name") {
		return nil
	}
	return err
}

// OpenUsers opens the shared users db, creating its tables if needed
func OpenUsers(path string) (*gorm.DB, error) {
	return open(path, usersSchema)
}

// interaction types
const (
	TypeSeed       = "seed" // a value loaded from an earlier system, never counts as a contribution
	TypeVisit      = "visit"
	TypeClick      = "click"
	TypeSearch     = "search"
	TypeSort       = "sort"
	TypeWebSearch  = "web_search"  // a web search for a row's info, opened from the cell panel
	TypeAIRequest  = "ai_request"  // opened the Ask AI placeholder, before the assistant exists
	TypeAIWish     = "ai_wish"     // answered how an AI assistant should work, and how much it may do alone
	TypeEditCancel = "edit_cancel" // a change was started in the cell panel but never confirmed: a near-mistake
	TypeEdit       = "edit"
	TypeRowAdd     = "row_add"
	TypeRowDelete  = "row_delete"
	TypeFlagRaise  = "flag_raise"
	TypeListChange = "list_change"
)

// user kinds
const (
	KindHuman  = "human"
	KindAgent  = "agent"
	KindSystem = "system"
)

type User struct {
	IDUser      int64   `gorm:"column:idUser;primaryKey;autoIncrement" json:"idUser"`
	Kind        string  `gorm:"column:kind" json:"kind"`
	Name        *string `gorm:"column:name" json:"name,omitempty"`
	ClientToken *string `gorm:"column:clientToken" json:"-"`
	CreatedAt   string  `gorm:"column:createdAt;default:(strftime('%Y-%m-%dT%H:%M:%fZ','now'))" json:"createdAt"`
}

func (User) TableName() string { return "User" }

type Session struct {
	IDSession int64  `gorm:"column:idSession;primaryKey;autoIncrement" json:"idSession"`
	IDUser    int64  `gorm:"column:idUser" json:"idUser"`
	Start     string `gorm:"column:start" json:"start"`
	End       string `gorm:"column:end" json:"end"`
}

func (Session) TableName() string { return "Session" }

type AgentKey struct {
	IDAgentKey int64  `gorm:"column:idAgentKey;primaryKey;autoIncrement"`
	IDUser     int64  `gorm:"column:idUser"`
	KeyHash    string `gorm:"column:keyHash"`
	Active     int64  `gorm:"column:active;default:1"`
}

func (AgentKey) TableName() string { return "AgentKey" }

type DataRow struct {
	IDRow  int64 `gorm:"column:idRow;primaryKey;autoIncrement" json:"idRow"`
	Active int64 `gorm:"column:active;default:1" json:"active"`
}

func (DataRow) TableName() string { return "Row" }

type DataColumn struct {
	IDColumn     int64  `gorm:"column:idColumn;primaryKey;autoIncrement" json:"idColumn"`
	Name         string `gorm:"column:name" json:"name"`
	IsMultiValue int64  `gorm:"column:isMultiValue" json:"isMultiValue"`
	IsListOnly   int64  `gorm:"column:isListOnly" json:"isListOnly"`
	PublicIssues int64  `gorm:"column:publicIssues" json:"publicIssues"`
	Active       int64  `gorm:"column:active" json:"active"`
}

func (DataColumn) TableName() string { return "Column" }

type CellValue struct {
	IDCellValue  int64  `gorm:"column:idCellValue;primaryKey;autoIncrement" json:"idCellValue"`
	IDRow        int64  `gorm:"column:idRow" json:"idRow"`
	IDColumn     int64  `gorm:"column:idColumn" json:"idColumn"`
	Value        string `gorm:"column:value" json:"value"`
	Active       int64  `gorm:"column:active" json:"active"`
	IsMultiValue int64  `gorm:"column:isMultiValue" json:"-"`
	IDSession    int64  `gorm:"column:idSession" json:"-"`
}

func (CellValue) TableName() string { return "CellValue" }

type Interaction struct {
	IDInteraction int64   `gorm:"column:idInteraction;primaryKey;autoIncrement" json:"idInteraction"`
	IDSession     int64   `gorm:"column:idSession" json:"-"`
	Type          string  `gorm:"column:type" json:"type"`
	IDRow         *int64  `gorm:"column:idRow" json:"idRow,omitempty"`
	IDColumn      *int64  `gorm:"column:idColumn" json:"idColumn,omitempty"`
	IDCellValue   *int64  `gorm:"column:idCellValue" json:"idCellValue,omitempty"`
	Details       *string `gorm:"column:details" json:"details,omitempty"`
}

func (Interaction) TableName() string { return "Interaction" }

type Flag struct {
	IDFlag         int64   `gorm:"column:idFlag;primaryKey;autoIncrement" json:"idFlag"`
	IDInteraction  int64   `gorm:"column:idInteraction" json:"-"`
	IDRow          int64   `gorm:"column:idRow" json:"idRow"`
	IDColumn       *int64  `gorm:"column:idColumn" json:"idColumn,omitempty"`
	IDCellValue    *int64  `gorm:"column:idCellValue" json:"idCellValue,omitempty"`
	Reason         string  `gorm:"column:reason" json:"reason"`
	Source         *string `gorm:"column:source" json:"source,omitempty"`
	SuggestedValue *string `gorm:"column:suggestedValue" json:"suggestedValue,omitempty"`
	Reviewer       *string `gorm:"column:reviewer" json:"reviewer,omitempty"`
	GithubIssue    *int64  `gorm:"column:githubIssue" json:"githubIssue,omitempty"`
}

// who the person raising a flag asked to review it. They always choose; flags from before the choice
// existed have none
const (
	ReviewerHuman  = "human"
	ReviewerAI     = "ai"
	ReviewerEither = "either"
)

// IsReviewer reports whether s is one of the reviewer choices
func IsReviewer(s string) bool {
	return s == ReviewerHuman || s == ReviewerAI || s == ReviewerEither
}

func (Flag) TableName() string { return "Flag" }

// Details encodes an interaction's type-specific data
func Details(data map[string]any) *string {
	if len(data) == 0 {
		return nil
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return nil
	}
	s := string(raw)
	return &s
}

// EncodeValues writes a multi-value cell the way the csv publishes it: a sorted JSON array, with
// HTML escaping left off so values like "Machine Learning & Data Mining" stay readable
func EncodeValues(values []string) string {
	sorted := append([]string{}, values...)
	sort.Strings(sorted)

	var out strings.Builder
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(sorted); err != nil {
		return "[]"
	}
	return strings.TrimSpace(out.String())
}

// SyncColumns makes the Column table match the dataset yaml, the one place columns are defined:
// new columns are added, settings updated, and columns no longer listed retired with their history kept
func SyncColumns(db *gorm.DB, yamlPath string) error {
	columns, err := datasets.ReadColumns(yamlPath)
	if err != nil {
		return err
	}

	return db.Transaction(func(tx *gorm.DB) error {
		listed := make([]string, 0, len(columns))
		for _, yc := range columns {
			listed = append(listed, yc.Name)

			want := DataColumn{
				Name:         yc.Name,
				IsMultiValue: boolInt(yc.IsMultiValue()),
				IsListOnly:   boolInt(yc.IsListOnly()),
				PublicIssues: boolInt(yc.AllowsPublicIssues()),
				Active:       1,
			}

			var existing DataColumn
			err := tx.Where("name = ?", yc.Name).Take(&existing).Error
			if err == gorm.ErrRecordNotFound {
				if err := tx.Exec(`INSERT INTO "Column"(name, isMultiValue, isListOnly, publicIssues, active) VALUES (?, ?, ?, ?, 1)`,
					want.Name, want.IsMultiValue, want.IsListOnly, want.PublicIssues).Error; err != nil {
					return err
				}
				continue
			}
			if err != nil {
				return err
			}

			// lines are stored differently for single and multi-value columns, so this can't just be flipped
			if existing.IsMultiValue != want.IsMultiValue {
				var lines int64
				if err := tx.Model(&CellValue{}).Where("idColumn = ?", existing.IDColumn).Count(&lines).Error; err != nil {
					return err
				}
				if lines > 0 {
					return fmt.Errorf("column %s: can't change between single and multi-value once it has values", yc.Name)
				}
			}

			if err := tx.Exec(`UPDATE "Column" SET isMultiValue = ?, isListOnly = ?, publicIssues = ?, active = 1 WHERE idColumn = ?`,
				want.IsMultiValue, want.IsListOnly, want.PublicIssues, existing.IDColumn).Error; err != nil {
				return err
			}
		}

		return tx.Exec(`UPDATE "Column" SET active = 0 WHERE name NOT IN ?`, listed).Error
	})
}

func boolInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// SystemSession returns a new session for a named system user (e.g. seed, admin), creating the user if needed
func SystemSession(usersDB *gorm.DB, name string) (int64, error) {
	var idSession int64
	err := usersDB.Transaction(func(tx *gorm.DB) error {
		var user User
		err := tx.Where("name = ? AND kind = ?", name, KindSystem).Take(&user).Error
		if err == gorm.ErrRecordNotFound {
			user = User{Kind: KindSystem, Name: &name}
			if err := tx.Omit("createdAt").Create(&user).Error; err != nil {
				return err
			}
		} else if err != nil {
			return err
		}

		now := Stamp(time.Now())
		session := Session{IDUser: user.IDUser, Start: now, End: now}
		if err := tx.Create(&session).Error; err != nil {
			return err
		}
		idSession = session.IDSession
		return nil
	})
	return idSession, err
}
