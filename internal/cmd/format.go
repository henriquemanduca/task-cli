package cmd

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
)

// Supported output formats
const (
	FormatCSV   = "csv"
	FormatTable = "table"
)

// validateFormat checks if the provided format string is supported.
// If format is empty, it returns the default "csv".
func validateFormat(format string) (string, error) {
	fmtLower := strings.ToLower(strings.TrimSpace(format))
	if fmtLower == "" {
		return FormatCSV, nil
	}
	switch fmtLower {
	case FormatCSV, FormatTable:
		return fmtLower, nil
	default:
		return "", fmt.Errorf("invalid format '%s'. Valid options: csv, table", format)
	}
}

// formatCSVField formats a single CSV cell according to RFC 4180.
// When alwaysQuote is true, non-placeholder values (anything other than "-") are always enclosed in quotes.
func formatCSVField(field string, alwaysQuote bool) string {
	needsQuote := (alwaysQuote && field != "-") || strings.ContainsAny(field, ",\"\r\n")
	if !needsQuote {
		return field
	}
	return `"` + strings.ReplaceAll(field, `"`, `""`) + `"`
}

func writeCSVRow(w io.Writer, fields []string, quoteIdx []bool) error {
	formatted := make([]string, len(fields))
	for i, field := range fields {
		alwaysQuote := i < len(quoteIdx) && quoteIdx[i]
		formatted[i] = formatCSVField(field, alwaysQuote)
	}
	_, err := fmt.Fprintln(w, strings.Join(formatted, ","))
	return err
}

// printOutput prints tabular data using the specified format ("csv" or "table").
// Optional quotedCols lists header names whose non-empty values are always quoted in CSV output.
// It writes to the given io.Writer (typically os.Stdout).
func printOutput(w io.Writer, format string, noHeader bool, headers []string, rows [][]string, quotedCols ...string) error {
	resolvedFormat, err := validateFormat(format)
	if err != nil {
		return err
	}

	if len(rows) == 0 {
		return nil
	}

	switch resolvedFormat {
	case FormatCSV:
		var quoteIdx []bool
		if len(quotedCols) > 0 && len(headers) > 0 {
			quotedSet := make(map[string]bool, len(quotedCols))
			for _, col := range quotedCols {
				quotedSet[col] = true
			}
			quoteIdx = make([]bool, len(headers))
			for i, h := range headers {
				quoteIdx[i] = quotedSet[h]
			}
		}

		if !noHeader && len(headers) > 0 {
			if err := writeCSVRow(w, headers, nil); err != nil {
				return err
			}
		}
		for _, row := range rows {
			if err := writeCSVRow(w, row, quoteIdx); err != nil {
				return err
			}
		}
		return nil

	case FormatTable:
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		if !noHeader && len(headers) > 0 {
			upperHeaders := make([]string, len(headers))
			for i, h := range headers {
				upperHeaders[i] = strings.ToUpper(h)
			}
			fmt.Fprintln(tw, strings.Join(upperHeaders, "\t"))
		}
		for _, row := range rows {
			fmt.Fprintln(tw, strings.Join(row, "\t"))
		}
		return tw.Flush()

	default:
		return fmt.Errorf("invalid format '%s'. Valid options: csv, table", format)
	}
}
