import React from 'react';
import { colors, monoFont } from "../config/theme";
import { kindIconPaths, provenanceKey, type GridProvenance, type MarkedKind } from "../lib/provenance";

// canvas shapes for the provenance icons, made once on first use
const iconShapes: Partial<Record<MarkedKind, Path2D>> = {};
const iconShape = (kind: MarkedKind) => (iconShapes[kind] ??= new Path2D(kindIconPaths[kind]));
const iconSize = 13;
import {
  DataEditor,
  type GridCell,
  GridCellKind,
  type GridColumn,
  type Item,
  type EditableGridCell,
  type BubbleCell,
  type GridSelection,
  type DataEditorRef,
} from "@glideapps/glide-data-grid";
import type { ColumnConfig, ColumnData } from '../interfaces/ColumnData';

// styling for the grid, from the shared dark palette. Glide's own defaults are light, so every surface is set
const gridTheme = {
  bgCell: colors.bg,
  bgCellMedium: colors.surfaceAlt,
  bgHeader: colors.surface,
  bgHeaderHasFocus: colors.raised,
  bgHeaderHovered: colors.raised,
  bgIconHeader: colors.textMuted,
  fgIconHeader: colors.bg,
  bgSearchResult: colors.blueSelected,

  textDark: colors.text,
  textMedium: colors.textMuted,
  textLight: colors.textFaint,
  textHeader: colors.textMuted,
  textHeaderSelected: "#ffffff",
  textGroupHeader: colors.textMuted,
  linkColor: colors.blueText,

  borderColor: colors.border,
  horizontalBorderColor: colors.border,
  drilldownBorder: colors.border,

  accentColor: colors.blue,
  accentFg: "#ffffff",
  accentLight: colors.blueTint,

  textBubble: "#ffffff",
  textBubbleSelected: "#ffffff",
  bgBubble: colors.blueSelected,
  bgBubbleSelected: colors.blue,

  fontFamily: monoFont,
};

// interface for data grid wrapper props
interface DataGridWrapperProps {
  columns: GridColumn[];
  filteredData: ColumnData[];
  onCellEdited?: ([col, row]: Item, newValue: EditableGridCell | BubbleCell) => void;
  onCellEditorActivated?: (cell: Item) => void;
  gridSelection?: GridSelection;
  onGridSelectionChange?: (newSelection: GridSelection) => void;
  gridWidth: number;
  columnSchema: Record<string, ColumnConfig>;

  onHeaderSort?: (colKey: string) => void;
  sortColKey?: string | null;
  sortDir?: "asc" | "desc";

  // lets the app scroll to a cell, e.g. when arriving from a github issue
  gridRef?: React.RefObject<DataEditorRef | null>;

  // cells whose values a person, agent, or admin made current; drawn as icons, the same in every condition
  provenance?: GridProvenance;
}

// component for the data grid - wraps the glide data editor and handles rendering cells based on column schema and applying custom styles
const DataGridWrapper: React.FC<DataGridWrapperProps> = ({
  columns,
  filteredData,
  onCellEdited,
  onCellEditorActivated,
  gridSelection,
  onGridSelectionChange,
  gridWidth,
  columnSchema,

  onHeaderSort,
  sortColKey = null,
  sortDir = "asc",
  gridRef,
  provenance,
}) => {
  // add sort indicators to column headers if sorting is applied and return the columns with the title and indicators for sorting 
  const columnsWithSort = columns.map((c) => {
    const key = c.id as string;
    const indicator = sortColKey === key ? (sortDir === "asc" ? " ▲" : " ▼") : "";
    return { ...c, title: `${c.title}${indicator}` };
  });

  // function to get the data for a given cell - handles rendering based on column schema and applies custom styling
  const getData = ([col, row]: Item): GridCell => {
    const colKey = columnsWithSort[col].id as string;
    const cellData = filteredData[row]?.[colKey];
    const colType = columnSchema[colKey].type || 'string';

    // if the column is a string array, render as a bubble cell 
    if (colType === 'string[]') {
      const bubbleData = Array.isArray(cellData) ? cellData as string[] : [];
      return {
        kind: GridCellKind.Bubble,
        data: bubbleData,
        allowOverlay: false,
      };
    }

    // default rendering as text cell for string and other types and handle unexpected data
    const textData = (cellData !== undefined && cellData !== null) ? String(cellData) : "";
    
    return {
      kind: GridCellKind.Text,
      data: textData,
      displayData: textData,
      allowOverlay: false,
    };
  };

  // render the data editor with the appropriate props and custom styling with zebra striping and handle header clicks for sorting 
  return (
    <DataEditor
      ref={gridRef as React.Ref<DataEditorRef>}
      columns={columnsWithSort}
      getCellContent={getData}
      rows={filteredData.length}
      onCellEdited={onCellEdited}
      rowMarkers="none"
      rowSelect="none"
      columnSelect="none"
      rangeSelect="cell"
      onCellActivated={onCellEditorActivated}
      onGridSelectionChange={onGridSelectionChange}
      gridSelection={gridSelection}
      showSearch={false}
      width={gridWidth}
      height="100%"

      theme={gridTheme}

      // provenance icons at the right edge of marked cells: one muted color for every kind, so none
      // carries more weight than another. Imported values are unmarked
      drawCell={(args, drawContent) => {
        drawContent();
        const kinds = provenance?.get(provenanceKey(filteredData[args.row]?.idRow, columnsWithSort[args.col].id as string));
        if (!kinds?.length) return;

        const { ctx, rect } = args;
        const gap = 3;
        const pad = 6;
        const width = kinds.length * iconSize + (kinds.length - 1) * gap;
        let x = rect.x + rect.width - pad - width;
        const y = rect.y + (rect.height - iconSize) / 2;

        ctx.save();
        // a patch of the cell's own color, so long text doesn't run under the icons
        if (!args.highlighted) {
          ctx.fillStyle = args.row % 2 === 0 ? colors.bg : colors.surfaceAlt;
          ctx.fillRect(x - 4, rect.y + 1, width + 4 + pad - 1, rect.height - 2);
        }
        ctx.fillStyle = colors.textMuted;
        for (const kind of kinds) {
          ctx.save();
          ctx.translate(x, y);
          ctx.scale(iconSize / 24, iconSize / 24);
          ctx.fill(iconShape(kind));
          ctx.restore();
          x += iconSize + gap;
        }
        ctx.restore();
      }}

      // glide table hack for zebra striping
      getRowThemeOverride={(rowIndex: number) => ({
        bgCell: rowIndex % 2 === 0 ? colors.bg : colors.surfaceAlt,
      })}

      // disable select all - not entirely working yet
      keybindings={{
        selectAll: false,
      }}

      onHeaderClicked={(col) => {
        const colKey = columns[col].id as string;
        onHeaderSort?.(colKey);
      }}
    />
  );
};

// export the component
export default DataGridWrapper;