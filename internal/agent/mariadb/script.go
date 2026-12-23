// SPDX-License-Identifier: AGPL-3.0-only

package mariadb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/yacineoualid/innkeeper/internal/agent/dump"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

// Script writes a dump as SQL, for the mariadb client or phpMyAdmin: the
// tables, then what whoever loads it becomes the definer of.
func (s *Server) Script(ctx context.Context, r dump.ScriptRequest, w io.Writer) error {
	if err := checkName(r.Database); err != nil {
		return err
	}
	var defs Definitions
	b := &limitedBuffer{left: maxDefinitions}
	err := r.Copy(ctx, DefinitionsSuffix, b)
	if err == nil {
		err = json.Unmarshal(b.Bytes(), &defs)
	}
	if err != nil {
		return fmt.Errorf("the backup's list of views and routines cannot be read: %w", err)
	}
	if defs.Format != definitionsFormat {
		return fmt.Errorf("the backup's list of views and routines has the form %d, which this agent does not know; update it", defs.Format)
	}
	if err := r.Copy(ctx, DataSuffix, w); err != nil {
		return err
	}
	_, err = io.WriteString(w, defs.script())
	return err
}

type limitedBuffer struct {
	bytes.Buffer
	left int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.left -= len(p); b.left < 0 {
		return 0, errors.New("it is too large")
	}
	return b.Buffer.Write(p)
}

// kindOrder has views last: they need functions as they are made, and one that
// no longer works stops the client that loads the file.
var kindOrder = []string{"FUNCTION", "PROCEDURE", "TRIGGER", "EVENT", "VIEW"}

// script makes all definitions, one after another.
func (d Definitions) script() string {
	if len(d.Definitions) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n--\n-- Views, routines, triggers and events. They run with the rights of whoever\n-- loads this file.\n--\n\nSET NAMES utf8mb4;\n")
	keep, reset := make([]string, len(definitionSettings)), make([]string, len(definitionSettings))
	for i, v := range definitionSettings {
		keep[i], reset[i] = "@ik_"+v+" = @@SESSION."+v, v+" = @ik_"+v
	}
	b.WriteString("SET " + strings.Join(keep, ", ") + ";\n")
	for _, kind := range kindOrder {
		for _, def := range inOrder(d.Definitions, kind) {
			b.WriteString("\nSET SESSION " + strings.Join(reset, ", SESSION ") + ";\n")
			for _, v := range definitionSettings {
				if value, ok := def.Settings[v]; ok {
					b.WriteString("SET SESSION " + v + " = " + literal(value) + ";\n")
				}
			}
			// Without OR REPLACE, which MySQL knows for views only.
			end := "ik" + database.GeneratePassword()[:13]
			b.WriteString("DROP " + kind + " IF EXISTS " + ident(def.Name) + ";\nDELIMITER " + end + "\nCREATE " + strings.TrimPrefix(def.Statement, "CREATE OR REPLACE ") + "\n" + end + "\nDELIMITER ;\n")
		}
	}
	b.WriteString("\nSET SESSION " + strings.Join(reset, ", SESSION ") + ";\n")
	return b.String()
}

// inOrder returns the definitions of a kind: views after those that they name,
// and the others as they are.
func inOrder(all []Definition, kind string) []Definition {
	var out, left []Definition
	for _, d := range all {
		if d.Kind == kind {
			left = append(left, d)
		}
	}
	for kind == "VIEW" && len(left) > 0 {
		i := slices.IndexFunc(left, func(d Definition) bool {
			return !slices.ContainsFunc(left, func(o Definition) bool { return o.Name != d.Name && strings.Contains(d.Statement, ident(o.Name)) })
		})
		if i < 0 {
			break // names that are also those of columns: as they are
		}
		out, left = append(out, left[i]), slices.Delete(left, i, i+1)
	}
	return append(out, left...)
}
