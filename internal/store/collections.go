package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Collections are small, schema-backed datasets owned by a Space. This file
// contains both persistence and the safe query compiler. User input never
// reaches SQL verbatim: fields are checked against the collection schema and
// JSON paths are always bound as parameters.

const (
	collectionDefaultLimit = 50
	collectionMaxLimit     = 200
	collectionMaxScanned   = 5000
)

// ErrTooMany means a query would scan more rows than collections allow.
var ErrTooMany = errors.New("too many")

const collectionSelect = `SELECT c.id,c.space_id,s.slug,c.slug,c.name,c.description,
	c.schema_json,c.current_schema_version,
	u.id,u.username,u.display_name,u.user_type,u.avatar_path,
	(SELECT COUNT(*) FROM collection_items i WHERE i.collection_id = c.id AND i.deleted_at IS NULL),
	c.created_at,c.updated_at,c.archived_at
	FROM collections c
	JOIN spaces s ON s.id = c.space_id
	JOIN users u ON u.id = c.created_by`

func scanCollection(row chainScanner) (*Collection, error) {
	var c Collection
	var schema string
	var avatar, archived sql.NullString
	err := row.Scan(&c.ID, &c.SpaceID, &c.SpaceSlug, &c.Slug, &c.Name, &c.Description,
		&schema, &c.CurrentSchemaVersion,
		&c.CreatedBy.ID, &c.CreatedBy.Username, &c.CreatedBy.DisplayName,
		&c.CreatedBy.UserType, &avatar,
		&c.ItemCount, &c.CreatedAt, &c.UpdatedAt, &archived)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	c.Schema = json.RawMessage(schema)
	if avatar.Valid && avatar.String != "" {
		url := "/api/v1/users/" + c.CreatedBy.Username + "/avatar"
		c.CreatedBy.AvatarURL = &url
	}
	if archived.Valid {
		c.ArchivedAt = &archived.String
	}
	return &c, nil
}

// ListCollections returns active collections in a Space with item counts.
func (s *Store) ListCollections(ctx context.Context, spaceID string) ([]Collection, error) {
	rows, err := s.db.QueryContext(ctx, collectionSelect+`
		WHERE c.space_id = ? AND c.archived_at IS NULL
		ORDER BY c.name COLLATE NOCASE, c.slug`, spaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Collection{}
	for rows.Next() {
		c, err := scanCollection(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

// CollectionBySlug returns an active collection in a Space.
func (s *Store) CollectionBySlug(ctx context.Context, spaceID, slug string) (*Collection, error) {
	row := s.db.QueryRowContext(ctx, collectionSelect+`
		WHERE c.space_id = ? AND c.slug = ? AND c.archived_at IS NULL`,
		spaceID, strings.ToLower(strings.TrimSpace(slug)))
	return scanCollection(row)
}

// CollectionByID returns an active collection by id.
func (s *Store) CollectionByID(ctx context.Context, id string) (*Collection, error) {
	row := s.db.QueryRowContext(ctx, collectionSelect+`
		WHERE c.id = ? AND c.archived_at IS NULL`, id)
	return scanCollection(row)
}

// CreateCollection validates the JSON Schema, inserts the collection and its
// first schema version.
func (s *Store) CreateCollection(ctx context.Context, spaceID, creatorID, slug, name, description string, schema json.RawMessage) (*Collection, error) {
	slug = strings.ToLower(strings.TrimSpace(slug))
	name = strings.TrimSpace(name)
	if slug == "" || name == "" {
		return nil, invalid("slug and name are required")
	}
	canonical, err := validateCollectionSchema(schema)
	if err != nil {
		return nil, err
	}
	id := NewID()
	now := Now()
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO collections
			(id,space_id,slug,name,description,schema_json,current_schema_version,created_by,created_at,updated_at)
			VALUES (?,?,?,?,?,?,1,?,?,?)`,
			id, spaceID, slug, name, description, string(canonical), creatorID, now, now); err != nil {
			if isUnique(err) {
				return ErrConflict
			}
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO collection_schema_versions
			(id,collection_id,version,schema_json,created_by,created_at) VALUES (?,?,1,?,?,?)`,
			NewID(), id, string(canonical), creatorID, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.CollectionByID(ctx, id)
}

// UpdateCollection changes metadata and optionally appends a new schema
// version. Existing items keep their old schema_version.
func (s *Store) UpdateCollection(ctx context.Context, collectionID, actorID string, name, description *string, schema json.RawMessage) (*Collection, error) {
	current, err := s.CollectionByID(ctx, collectionID)
	if err != nil {
		return nil, err
	}
	newName := current.Name
	newDesc := current.Description
	if name != nil {
		newName = strings.TrimSpace(*name)
		if newName == "" {
			return nil, invalid("name is required")
		}
	}
	if description != nil {
		newDesc = *description
	}

	var canonical json.RawMessage
	schemaChanged := false
	if len(schema) > 0 && !bytes.Equal(bytes.TrimSpace(schema), []byte("null")) {
		canonical, err = validateCollectionSchema(schema)
		if err != nil {
			return nil, err
		}
		schemaChanged = !bytes.Equal(canonical, bytes.TrimSpace(current.Schema))
	}

	now := Now()
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		if schemaChanged {
			next := current.CurrentSchemaVersion + 1
			if _, err := tx.ExecContext(ctx, `INSERT INTO collection_schema_versions
				(id,collection_id,version,schema_json,created_by,created_at) VALUES (?,?,?,?,?,?)`,
				NewID(), collectionID, next, string(canonical), actorID, now); err != nil {
				if isUnique(err) {
					return ErrConflict
				}
				return err
			}
			_, err := tx.ExecContext(ctx, `UPDATE collections
				SET name = ?, description = ?, schema_json = ?, current_schema_version = ?, updated_at = ?
				WHERE id = ?`, newName, newDesc, string(canonical), next, now, collectionID)
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE collections
			SET name = ?, description = ?, updated_at = ? WHERE id = ?`,
			newName, newDesc, now, collectionID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.CollectionByID(ctx, collectionID)
}

// ArchiveCollection soft-deletes a collection.
func (s *Store) ArchiveCollection(ctx context.Context, collectionID string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE collections
		SET archived_at = ?, updated_at = ? WHERE id = ? AND archived_at IS NULL`,
		Now(), Now(), collectionID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

const collectionItemSelect = `SELECT i.id,i.collection_id,i.schema_version,i.data_json,
	u.id,u.username,u.display_name,u.user_type,u.avatar_path,
	i.source_post_id,i.source_comment_id,i.created_at,i.updated_at,i.deleted_at,
	c.space_id,s.slug
	FROM collection_items i
	JOIN collections c ON c.id = i.collection_id
	JOIN spaces s ON s.id = c.space_id
	JOIN users u ON u.id = i.created_by`

func scanCollectionItem(row chainScanner, withSpace bool) (*CollectionItem, error) {
	var it CollectionItem
	var data string
	var avatar, postID, commentID, deleted sql.NullString
	dest := []any{&it.ID, &it.CollectionID, &it.SchemaVersion, &data,
		&it.CreatedBy.ID, &it.CreatedBy.Username, &it.CreatedBy.DisplayName,
		&it.CreatedBy.UserType, &avatar,
		&postID, &commentID, &it.CreatedAt, &it.UpdatedAt, &deleted}
	if withSpace {
		dest = append(dest, &it.SpaceID, &it.SpaceSlug)
	}
	if err := row.Scan(dest...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	it.Item = json.RawMessage(data)
	if avatar.Valid && avatar.String != "" {
		url := "/api/v1/users/" + it.CreatedBy.Username + "/avatar"
		it.CreatedBy.AvatarURL = &url
	}
	if postID.Valid {
		it.SourcePostID = &postID.String
	}
	if commentID.Valid {
		it.SourceCommentID = &commentID.String
	}
	if deleted.Valid {
		it.DeletedAt = &deleted.String
	}
	return &it, nil
}

// CollectionItemByID returns a non-deleted item with its Space location.
func (s *Store) CollectionItemByID(ctx context.Context, itemID string) (*CollectionItem, error) {
	row := s.db.QueryRowContext(ctx, collectionItemSelect+`
		WHERE i.id = ? AND i.deleted_at IS NULL AND c.archived_at IS NULL`, itemID)
	return scanCollectionItem(row, true)
}

// AddCollectionItem validates an item against the current schema and inserts it.
func (s *Store) AddCollectionItem(ctx context.Context, collectionID, actorID string, data json.RawMessage, sourcePostID, sourceCommentID *string) (*CollectionItem, error) {
	var schemaJSON string
	var version int
	err := s.db.QueryRowContext(ctx, `SELECT schema_json,current_schema_version
		FROM collections WHERE id = ? AND archived_at IS NULL`, collectionID).Scan(&schemaJSON, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	compact, err := validateCollectionItem(json.RawMessage(schemaJSON), data)
	if err != nil {
		return nil, err
	}
	id := NewID()
	now := Now()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO collection_items
		(id,collection_id,schema_version,data_json,created_by,source_post_id,source_comment_id,created_at,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?)`,
		id, collectionID, version, string(compact), actorID, sourcePostID, sourceCommentID, now, now); err != nil {
		return nil, err
	}
	return s.CollectionItemByID(ctx, id)
}

// UpdateCollectionItem validates against the item's original schema version.
func (s *Store) UpdateCollectionItem(ctx context.Context, itemID string, data json.RawMessage) (*CollectionItem, error) {
	item, err := s.CollectionItemByID(ctx, itemID)
	if err != nil {
		return nil, err
	}
	var schemaJSON string
	err = s.db.QueryRowContext(ctx, `SELECT schema_json FROM collection_schema_versions
		WHERE collection_id = ? AND version = ?`, item.CollectionID, item.SchemaVersion).Scan(&schemaJSON)
	if errors.Is(err, sql.ErrNoRows) {
		err = s.db.QueryRowContext(ctx, `SELECT schema_json FROM collections
			WHERE id = ? AND current_schema_version = ?`, item.CollectionID, item.SchemaVersion).Scan(&schemaJSON)
	}
	if err != nil {
		return nil, err
	}
	compact, err := validateCollectionItem(json.RawMessage(schemaJSON), data)
	if err != nil {
		return nil, err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE collection_items
		SET data_json = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`,
		string(compact), Now(), itemID)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, ErrNotFound
	}
	return s.CollectionItemByID(ctx, itemID)
}

// DeleteCollectionItem soft-deletes an item.
func (s *Store) DeleteCollectionItem(ctx context.Context, itemID string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE collection_items
		SET deleted_at = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`,
		Now(), Now(), itemID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ListCollectionItems returns active items and the total count.
func (s *Store) ListCollectionItems(ctx context.Context, collectionID string, limit, offset int) ([]CollectionItem, int, error) {
	if limit <= 0 {
		limit = collectionDefaultLimit
	}
	if limit > collectionMaxLimit {
		limit = collectionMaxLimit
	}
	if offset < 0 {
		offset = 0
	}
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM collection_items
		WHERE collection_id = ? AND deleted_at IS NULL`, collectionID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, collectionItemSelect+`
		WHERE i.collection_id = ? AND i.deleted_at IS NULL
		ORDER BY i.created_at DESC, i.id DESC LIMIT ? OFFSET ?`,
		collectionID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []CollectionItem{}
	for rows.Next() {
		it, err := scanCollectionItem(rows, true)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *it)
	}
	return out, total, rows.Err()
}

// QueryCollection compiles and runs the safe filter/sort/aggregate contract.
func (s *Store) QueryCollection(ctx context.Context, collectionID string, q CollectionQuery) (*CollectionQueryResult, error) {
	collection, err := s.CollectionByID(ctx, collectionID)
	if err != nil {
		return nil, err
	}
	allowed := collectionFieldSet(collection.Schema)
	builder := &collectionQueryBuilder{allowed: allowed}

	where := "i.collection_id = ? AND i.deleted_at IS NULL"
	baseArgs := []any{collectionID}
	if len(q.Filter) > 0 {
		cond, err := builder.condition(q.Filter, 0)
		if err != nil {
			return nil, err
		}
		where += " AND (" + cond + ")"
		baseArgs = append(baseArgs, builder.args...)
	}

	// Cap the scan so a bad query cannot walk an unbounded dataset.
	var scanned int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM (
		SELECT 1 FROM collection_items i WHERE `+where+` LIMIT ?)`,
		append(append([]any{}, baseArgs...), collectionMaxScanned+1)...).Scan(&scanned); err != nil {
		return nil, err
	}
	if scanned > collectionMaxScanned {
		return nil, fmt.Errorf("%w: query matched more than %d items; add filters", ErrTooMany, collectionMaxScanned)
	}

	limit := q.Limit
	if limit <= 0 {
		limit = collectionDefaultLimit
	}
	if limit > collectionMaxLimit {
		limit = collectionMaxLimit
	}
	offset := q.Offset
	if offset < 0 {
		offset = 0
	}

	order, orderArgs, err := builder.order(q.Sort)
	if err != nil {
		return nil, err
	}
	itemArgs := append(append([]any{}, baseArgs...), orderArgs...)
	itemArgs = append(itemArgs, limit, offset)
	rows, err := s.db.QueryContext(ctx, collectionItemSelect+`
		WHERE `+where+` ORDER BY `+order+`, i.id DESC LIMIT ? OFFSET ?`, itemArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []CollectionItem{}
	for rows.Next() {
		it, err := scanCollectionItem(rows, true)
		if err != nil {
			return nil, err
		}
		items = append(items, *it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	aggregates := []CollectionAggregateResult{}
	for _, agg := range q.Aggregate {
		result, err := s.runAggregate(ctx, where, baseArgs, allowed, agg)
		if err != nil {
			return nil, err
		}
		aggregates = append(aggregates, result)
	}

	return &CollectionQueryResult{Items: items, Aggregates: aggregates, Total: scanned}, nil
}

func (s *Store) runAggregate(ctx context.Context, where string, baseArgs []any, allowed map[string]bool, agg CollectionAggregate) (CollectionAggregateResult, error) {
	op := strings.ToLower(strings.TrimSpace(agg.Op))
	field := strings.TrimSpace(agg.Field)
	result := CollectionAggregateResult{Op: op, Field: field}
	switch op {
	case "count":
		var n int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM collection_items i WHERE `+where,
			baseArgs...).Scan(&n); err != nil {
			return result, err
		}
		result.Value = n
		return result, nil
	case "sum", "avg", "min", "max", "group_by":
		if !allowed[field] || field == "" {
			return result, invalid("unknown aggregate field %q", field)
		}
	default:
		return result, invalid("unsupported aggregate %q", agg.Op)
	}

	expr, exprArgs, err := aggregateExpression(field)
	if err != nil {
		return result, err
	}
	args := append(append([]any{}, exprArgs...), baseArgs...)
	if op == "group_by" {
		rows, err := s.db.QueryContext(ctx, `SELECT `+expr+` AS group_value, COUNT(*) AS n
			FROM collection_items i WHERE `+where+`
			GROUP BY group_value ORDER BY n DESC, group_value ASC LIMIT 200`, args...)
		if err != nil {
			return result, err
		}
		defer rows.Close()
		result.Groups = []CollectionGroup{}
		for rows.Next() {
			var value any
			var count int
			if err := rows.Scan(&value, &count); err != nil {
				return result, err
			}
			result.Groups = append(result.Groups, CollectionGroup{Value: normalizeSQLValue(value), Count: count})
		}
		return result, rows.Err()
	}

	funcs := map[string]string{"sum": "SUM", "avg": "AVG", "min": "MIN", "max": "MAX"}
	var value any
	if err := s.db.QueryRowContext(ctx, `SELECT `+funcs[op]+`(`+expr+`)
		FROM collection_items i WHERE `+where, args...).Scan(&value); err != nil {
		return result, err
	}
	result.Value = normalizeSQLValue(value)
	return result, nil
}

type collectionQueryBuilder struct {
	allowed map[string]bool
	args    []any
}

func (b *collectionQueryBuilder) field(field string) (expr string, path any, isColumn bool, err error) {
	field = strings.TrimSpace(field)
	if field == "" {
		return "", nil, false, invalid("field is required")
	}
	if field == "created_at" || field == "updated_at" {
		return "i." + field, nil, true, nil
	}
	if !b.allowed[field] {
		return "", nil, false, invalid("unknown field %q", field)
	}
	return "json_extract(i.data_json, ?)", jsonFieldPath(field), false, nil
}

func (b *collectionQueryBuilder) bindPath(path any, isColumn bool) {
	if !isColumn {
		b.args = append(b.args, path)
	}
}

func (b *collectionQueryBuilder) condition(filter map[string]any, depth int) (string, error) {
	if depth > 8 {
		return "", invalid("filter is nested too deeply")
	}
	keys := make([]string, 0, len(filter))
	for key := range filter {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		value := filter[key]
		switch key {
		case "$and", "$or":
			list, ok := value.([]any)
			if !ok {
				return "", invalid("%s expects an array", key)
			}
			if len(list) > 50 {
				return "", invalid("%s has too many clauses", key)
			}
			sub := make([]string, 0, len(list))
			for _, raw := range list {
				obj, ok := raw.(map[string]any)
				if !ok {
					return "", invalid("%s clauses must be objects", key)
				}
				cond, err := b.condition(obj, depth+1)
				if err != nil {
					return "", err
				}
				sub = append(sub, "("+cond+")")
			}
			switch {
			case key == "$and" && len(sub) == 0:
				parts = append(parts, "1=1")
			case key == "$or" && len(sub) == 0:
				parts = append(parts, "1=0")
			default:
				joiner := " AND "
				if key == "$or" {
					joiner = " OR "
				}
				parts = append(parts, "("+strings.Join(sub, joiner)+")")
			}
		default:
			if strings.HasPrefix(key, "$") {
				return "", invalid("unsupported filter operator %q", key)
			}
			cond, err := b.fieldCondition(key, value)
			if err != nil {
				return "", err
			}
			parts = append(parts, cond)
		}
	}
	if len(parts) == 0 {
		return "1=1", nil
	}
	return strings.Join(parts, " AND "), nil
}

func (b *collectionQueryBuilder) fieldCondition(field string, value any) (string, error) {
	expr, path, isColumn, err := b.field(field)
	if err != nil {
		return "", err
	}
	ops, ok := value.(map[string]any)
	if !ok {
		return b.scalarCondition(expr, path, isColumn, "$eq", value)
	}
	if len(ops) == 0 {
		return "", invalid("empty filter for field %q", field)
	}
	keys := make([]string, 0, len(ops))
	for key := range ops {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, op := range keys {
		part, err := b.scalarCondition(expr, path, isColumn, op, ops[op])
		if err != nil {
			return "", err
		}
		parts = append(parts, part)
	}
	return "(" + strings.Join(parts, " AND ") + ")", nil
}

func (b *collectionQueryBuilder) scalarCondition(expr string, path any, isColumn bool, op string, value any) (string, error) {
	switch op {
	case "$eq":
		b.bindPath(path, isColumn)
		b.args = append(b.args, bindFilterValue(value))
		return expr + " IS ?", nil
	case "$ne":
		b.bindPath(path, isColumn)
		b.args = append(b.args, bindFilterValue(value))
		return expr + " IS NOT ?", nil
	case "$gt", "$gte", "$lt", "$lte":
		if value == nil {
			return "", invalid("%s does not accept null", op)
		}
		sqlOps := map[string]string{"$gt": ">", "$gte": ">=", "$lt": "<", "$lte": "<="}
		b.bindPath(path, isColumn)
		b.args = append(b.args, bindFilterValue(value))
		return expr + " " + sqlOps[op] + " ?", nil
	case "$in":
		list, ok := value.([]any)
		if !ok || len(list) == 0 {
			return "", invalid("$in expects a non-empty array")
		}
		if len(list) > 200 {
			return "", invalid("$in accepts at most 200 values")
		}
		placeholders := make([]string, 0, len(list))
		hasNull := false
		values := make([]any, 0, len(list))
		for _, item := range list {
			if item == nil {
				hasNull = true
				continue
			}
			values = append(values, bindFilterValue(item))
			placeholders = append(placeholders, "?")
		}
		b.bindPath(path, isColumn)
		b.args = append(b.args, values...)
		if len(placeholders) == 0 {
			return expr + " IS NULL", nil
		}
		clause := expr + " IN (" + strings.Join(placeholders, ",") + ")"
		if hasNull {
			b.bindPath(path, isColumn)
			clause = "(" + clause + " OR " + expr + " IS NULL)"
		}
		return clause, nil
	case "$contains":
		if value == nil {
			return "", invalid("$contains does not accept null")
		}
		if isColumn {
			b.args = append(b.args, fmt.Sprint(value))
			return "instr(CAST(" + expr + " AS TEXT), ?) > 0", nil
		}
		b.args = append(b.args, path, path, bindFilterValue(value), path, fmt.Sprint(value))
		return "(json_type(i.data_json, ?) = 'array' AND EXISTS (SELECT 1 FROM json_each(i.data_json, ?) je WHERE je.value = ?)) OR instr(CAST(" + expr + " AS TEXT), ?) > 0", nil
	case "$exists":
		flag, ok := value.(bool)
		if !ok {
			return "", invalid("$exists expects a boolean")
		}
		if isColumn {
			if flag {
				return expr + " IS NOT NULL", nil
			}
			return expr + " IS NULL", nil
		}
		b.args = append(b.args, path)
		if flag {
			return "json_type(i.data_json, ?) IS NOT NULL", nil
		}
		return "json_type(i.data_json, ?) IS NULL", nil
	default:
		return "", invalid("unsupported operator %q", op)
	}
}

func (b *collectionQueryBuilder) order(sorts []CollectionSort) (string, []any, error) {
	if len(sorts) == 0 {
		return "i.created_at DESC", nil, nil
	}
	if len(sorts) > 4 {
		return "", nil, invalid("at most 4 sort fields are allowed")
	}
	parts := make([]string, 0, len(sorts))
	args := []any{}
	for _, sortSpec := range sorts {
		field := strings.TrimSpace(sortSpec.Field)
		if field == "" {
			return "", nil, invalid("sort field is required")
		}
		dir := strings.ToLower(strings.TrimSpace(sortSpec.Dir))
		if dir == "" {
			dir = "asc"
		}
		if dir != "asc" && dir != "desc" {
			return "", nil, invalid("sort direction must be asc or desc")
		}
		builder := &collectionQueryBuilder{allowed: b.allowed}
		expr, path, isColumn, err := builder.field(field)
		if err != nil {
			return "", nil, err
		}
		builder.bindPath(path, isColumn)
		parts = append(parts, expr+" "+strings.ToUpper(dir))
		args = append(args, builder.args...)
	}
	return strings.Join(parts, ", "), args, nil
}

func aggregateExpression(field string) (string, []any, error) {
	if field == "created_at" || field == "updated_at" {
		return "i." + field, nil, nil
	}
	return "json_extract(i.data_json, ?)", []any{jsonFieldPath(field)}, nil
}

func jsonFieldPath(field string) string {
	quoted, _ := json.Marshal(field)
	return "$." + string(quoted)
}

func bindFilterValue(value any) any {
	switch value.(type) {
	case map[string]any, []any:
		raw, _ := json.Marshal(value)
		return string(raw)
	default:
		return value
	}
}

func normalizeSQLValue(value any) any {
	if b, ok := value.([]byte); ok {
		return string(b)
	}
	return value
}

func collectionFieldSet(schema json.RawMessage) map[string]bool {
	out := map[string]bool{"created_at": true, "updated_at": true}
	var doc struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(schema, &doc); err == nil {
		for key := range doc.Properties {
			out[key] = true
		}
	}
	return out
}

type noExternalLoader struct{}

func (noExternalLoader) Load(string) (any, error) {
	return nil, errors.New("external schema references are not allowed")
}

// Schema validation ---------------------------------------------------------

func validateCollectionSchema(raw json.RawMessage) (json.RawMessage, error) {
	doc, err := decodeJSONValue(raw)
	if err != nil {
		return nil, invalid("schema must be valid JSON: %v", err)
	}
	object, ok := doc.(map[string]any)
	if !ok {
		return nil, invalid("schema must be a JSON object")
	}
	// Collection items are always JSON objects; a schema for arrays or scalars
	// can never validate an item, so reject it up front.
	if rawType, present := object["type"]; present {
		if typeName, ok := rawType.(string); !ok || typeName != "object" {
			return nil, invalid("collection schema must have type: object")
		}
	}
	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	compiler.AssertFormat()
	compiler.UseLoader(noExternalLoader{})
	const location = "https://relay.local/collection-schema.json"
	if err := compiler.AddResource(location, doc); err != nil {
		return nil, invalid("invalid schema: %v", err)
	}
	if _, err := compiler.Compile(location); err != nil {
		return nil, invalid("invalid schema: %s", truncateError(err.Error()))
	}
	canonical, err := json.Marshal(doc)
	if err != nil {
		return nil, invalid("invalid schema")
	}
	return canonical, nil
}

func validateCollectionItem(schemaJSON, data json.RawMessage) (json.RawMessage, error) {
	doc, err := decodeJSONValue(data)
	if err != nil {
		return nil, invalid("item must be valid JSON: %v", err)
	}
	if _, ok := doc.(map[string]any); !ok {
		return nil, invalid("item must be a JSON object")
	}
	schemaDoc, err := decodeJSONValue(schemaJSON)
	if err != nil {
		return nil, invalid("stored schema is invalid")
	}
	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	compiler.AssertFormat()
	compiler.UseLoader(noExternalLoader{})
	const location = "https://relay.local/collection-item-schema.json"
	if err := compiler.AddResource(location, schemaDoc); err != nil {
		return nil, invalid("stored schema is invalid")
	}
	compiled, err := compiler.Compile(location)
	if err != nil {
		return nil, invalid("stored schema is invalid")
	}
	if err := compiled.Validate(doc); err != nil {
		return nil, invalid("item does not match schema: %s", truncateError(err.Error()))
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, data); err != nil {
		return nil, invalid("item must be valid JSON")
	}
	return json.RawMessage(buf.Bytes()), nil
}

func decodeJSONValue(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, fmt.Errorf("trailing data")
	}
	var extra any
	if err := dec.Decode(&extra); err == nil {
		return nil, fmt.Errorf("trailing data")
	}
	return doc, nil
}

func truncateError(msg string) string {
	msg = strings.TrimSpace(msg)
	if len(msg) > 1000 {
		return msg[:1000] + "…"
	}
	return msg
}

// ParseCollectionSort accepts the documented array form as well as a single
// object or "field:desc" string for convenience.
func ParseCollectionSort(raw json.RawMessage) ([]CollectionSort, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	if trimmed[0] == '"' {
		var spec string
		if err := json.Unmarshal(trimmed, &spec); err != nil {
			return nil, invalid("invalid sort")
		}
		spec = strings.TrimSpace(spec)
		dir := "asc"
		if field, rest, ok := strings.Cut(spec, ":"); ok {
			spec, dir = strings.TrimSpace(field), strings.TrimSpace(rest)
		} else if field, rest, ok := strings.Cut(spec, " "); ok {
			spec, dir = strings.TrimSpace(field), strings.TrimSpace(rest)
		}
		return []CollectionSort{{Field: spec, Dir: dir}}, nil
	}
	var list []CollectionSort
	if trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return nil, invalid("invalid sort")
		}
		return list, nil
	}
	var one CollectionSort
	if err := json.Unmarshal(trimmed, &one); err != nil {
		return nil, invalid("invalid sort")
	}
	return []CollectionSort{one}, nil
}
