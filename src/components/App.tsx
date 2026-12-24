import './App.css';
import { ThemeProvider } from '@mui/material/styles';
import { colors, theme } from '../config/theme';
import "@glideapps/glide-data-grid/dist/index.css";
import React, { useState, useEffect, useRef } from 'react';
import { Snackbar } from '@mui/material';
import { CompactSelection, type DataEditorRef, type GridSelection, type Item, type GridColumn } from "@glideapps/glide-data-grid";
import { fetchCsvData } from '../utils/csvParser';
import type { ColumnData } from '../interfaces/ColumnData';
import useWindowWidth from '../hooks/useWindow';
import Alert from './Alerts';
import FilterBar from './Filter';
import ActionButtons from './ActionButtons';
import DataGridWrapper from './DataGridWrapper';
import CellPanel from './CellPanel';
import AddRowFooter from './AddRowFooter';
import DeleteRowFooter from './DeleteRowFooter';
import { createRow, deleteRow, logInteraction, recordCellClick, recordColumnSearch, recordSort } from "../lib/interactions"
import type { ColumnConfig } from '../interfaces/ColumnData';
import { getChanges, getColumns, getColumnValues } from "../lib/edits";
import { checkBackendHealth } from '../lib/health';
import { buildRowSearchQuery } from '../lib/webSearch';
import { getGridProvenance, type GridProvenance } from '../lib/provenance';
import { datasetFiles, datasetLabels } from "../config/AppConfig";
import {
  getColumnMatches,
  valueToString,
  sortRows,
  applyChanges,
  handleAlertSnackbarClose,
  handleContributionSnackbarClose,
  handleHomePage,
  handleData,
  handleEditHistory
} from "../utils/gridHelper";


export default function App() {
  // create portal div if it doesn't exist to render modals into
  useEffect(() => {
    const portalDiv = document.getElementById('portal');

    if (!portalDiv) {
      const newPortalDiv = document.createElement('div');
      newPortalDiv.id = 'portal';
      document.body.appendChild(newPortalDiv);
    }
  }, []);

  const [backendAvailable, setBackendAvailable] = useState<boolean>(false);
  // which cells people, agents, or admins made current, for the grid's provenance icons
  const [provenance, setProvenance] = useState<GridProvenance>(new Map());
  // the side panel starts below the top bar, so the bar and its provenance key stay visible
  const topBarRef = useRef<HTMLDivElement>(null);
  const [topBarHeight, setTopBarHeight] = useState(0);
  useEffect(() => {
    const bar = topBarRef.current;
    if (!bar) return;
    const observer = new ResizeObserver(() => setTopBarHeight(bar.offsetHeight));
    observer.observe(bar);
    return () => observer.disconnect();
  }, []);
  const refreshProvenance = () =>
    getGridProvenance()
      .then(setProvenance)
      .catch((err) => console.error("Failed to load provenance:", err));

  const gridWidth = useWindowWidth();

  const [columns, setColumns] = useState<GridColumn[]>([]);
  const [data, setData] = useState<ColumnData[]>([]);
  const [filteredData, setFilteredData] = useState<ColumnData[]>([]);
  const [optionsLists, setOptionsLists] = useState<Record<string, string[]>>({});
  const [columnSchema, setColumnSchema] = useState<Record<string, ColumnConfig>>({});
  const [columnFilters, setColumnFilters] = useState<Record<string, string>>({});
  const [isAddingRow, setIsAddingRow] = useState<boolean>(false);
  const [newRowData, setNewRowData] = useState<ColumnData>({});
  // the cell open in the panel, by row id so it stays right when filters and sorting move rows
  const [panelCell, setPanelCell] = useState<{ idRow: number; colKey: string } | null>(null);
  const gridRef = useRef<DataEditorRef>(null);
  // the page-load work below reruns on resize, but what's logged and opened should only happen once
  const pageLoadHandled = useRef<boolean>(false);

  const [gridSelection, setGridSelection] = useState<GridSelection>({
    current: undefined,
    rows: CompactSelection.empty(),
    columns: CompactSelection.empty(),
  });

  type SortDir = "asc" | "desc";

  const [sortColKey, setSortColKey] = useState<string | null>(null);
  const [sortDir, setSortDir] = useState<SortDir>("asc");

  const [alertSnackbarOpen, setAlertSnackbarOpen] = useState<boolean>(false);
  const [contributionSnackbarOpen, setContributionSnackbarOpen] = useState<boolean>(false);

  const [isDeletingRow, setIsDeletingRow] = useState<boolean>(false);
  const [deleteComment, setDeleteComment] = useState<string>("");
  const [pendingDeleteRows, setPendingDeleteRows] = useState<ColumnData[]>([]);

  // column name -> column id
  const [columnIds, setColumnIds] = useState<Record<string, number>>({});

  const [flashDowntimeMessage, setFlashDowntimeMessage] = useState(false);
  const [rowError, setRowError] = useState<string>("");

  // get the dataset we're in from the url
  const base = import.meta.env.BASE_URL;
  const dataset = window.location.pathname
    .replace(base, "")
    .split("/")
    .filter(Boolean)[0];

  // gather data from csv and yaml, get suggestion type ids, and apply any filters from the url and record the searches if so
  useEffect(() => {
    const fetchData = async () => {
      try {
        // only do certain things if backend is healthy and available
        const isHealthy = await checkBackendHealth();
        setBackendAvailable(isHealthy);
        console.log("Backend health:", isHealthy);
        if (isHealthy) refreshProvenance();

        const { gridColumns, parsedData, optionsLists, columnSchema } =
          await fetchCsvData(
            gridWidth,
            `${base}${datasetFiles[dataset].csv}`,
            `${base}${datasetFiles[dataset].yaml}`
          );
  
        // the csv is rebuilt on a schedule, so apply what's changed since then
        let rows = parsedData;
        // column name -> column id, also used below before state has updated
        const idMap: Record<string, number> = {};

        if (isHealthy) {
          try {
            const [serverColumns, changes] = await Promise.all([getColumns(), getChanges()]);
            for (const column of serverColumns) {
              idMap[column.name] = column.idColumn;
            }
            rows = applyChanges(parsedData, changes, columnSchema);
          } catch (error) {
            console.error("Error fetching columns and recent changes:", error);
          }
          setColumnIds(idMap);
        }

        setColumns(gridColumns);
        setData(rows);
        setFilteredData(rows);
        setOptionsLists(optionsLists);
        setColumnSchema(columnSchema);

        const params = new URLSearchParams(window.location.search);
        const initialFilters: Record<string, string> = {};
        const columnKeys = gridColumns.map((col) => col.id as string);
  
        columnKeys.forEach((name) => {
          const value = params.get(name);
          if (value) {
            initialFilters[name] = value;
          }
        });
  
        setColumnFilters(initialFilters);

        const urlFilterCount = Object.values(initialFilters).filter(
          (v) => v && v.trim() !== ""
        ).length;

        const isFirstLoad = !pageLoadHandled.current;
        pageLoadHandled.current = true;

        // a link from a github issue opens that cell, and the visit records which flag brought the person here
        const linkedRow = Number(params.get("row")) || undefined;
        const linkedCol = params.get("col") ?? undefined;
        const fromFlag = Number(params.get("fromFlag")) || undefined;

        if (isFirstLoad && isHealthy) {
          logInteraction("visit", {
            idRow: linkedRow,
            idColumn: linkedCol ? idMap[linkedCol] : undefined,
            details: fromFlag ? { fromFlag } : undefined,
          });
        }

        if (isFirstLoad && linkedRow) {
          openLinkedCell(linkedRow, linkedCol, rows, gridColumns);
        }

        if (isFirstLoad && isHealthy) {
          for (const [colKey, value] of Object.entries(initialFilters)) {
            const trimmed = value.trim();
            if (!trimmed) continue;

            const matchedValues = getColumnMatches(colKey, value, parsedData);
            const lowerSearch = trimmed.toLowerCase();
            const hasExactMatch = matchedValues.some(
              (m) => m.toLowerCase() === lowerSearch
            );

            const isPartial = !hasExactMatch;
            const isMulti = urlFilterCount > 1;
            const isFromURL = true;

            recordColumnSearch(
              idMap[colKey],
              value,
              matchedValues,
              isPartial,
              isMulti,
              isFromURL
            );
          }
        }

        const initialNewRowData: ColumnData = {};
        for (const key of columnKeys) {
          initialNewRowData[key] =
            columnSchema[key]?.type === "string[]" ? [] : "";
        }
  
        setNewRowData(initialNewRowData);
      } catch (error) {
        console.error("Error fetching data:", error);
      }
    };
  
    fetchData();
  }, [gridWidth]);

  // open the panel on a linked row and cell, and scroll the grid to it
  const openLinkedCell = (idRow: number, colKey: string | undefined, rows: ColumnData[], gridColumns: GridColumn[]) => {
    const row = rows.findIndex((r) => Number(r["idRow"]) === idRow);
    if (row < 0) {
      return;
    }

    const col = Math.max(0, gridColumns.findIndex((c) => c.id === colKey));
    const key = gridColumns[col]?.id as string | undefined;
    if (!key) {
      return;
    }

    setPanelCell({ idRow, colKey: key });
    setGridSelection({
      current: { cell: [col, row], range: { x: col, y: row, width: 1, height: 1 }, rangeStack: [] },
      rows: CompactSelection.empty(),
      columns: CompactSelection.empty(),
    });
    // the grid has to render the rows before it can scroll to one
    setTimeout(() => gridRef.current?.scrollTo(col, row, "both", 0, 0, { vAlign: "center" }), 100);
  };

  // re-apply filters and sorting whenever relevant state changes
  useEffect(() => {
    if (columns.length === 0 || data.length === 0) return;

    const filtered = data.filter((row) =>
      columns.every((col) => {
        const colKey = col.id as string;
        const filterValue = columnFilters[colKey];

        if (!filterValue) return true;

        const cellValue = row[colKey];

        if (Array.isArray(cellValue)) {
          return cellValue.some((val) =>
            val.toString().toLowerCase().includes(filterValue.toLowerCase())
          );
        }

        return cellValue?.toString().toLowerCase().includes(filterValue.toLowerCase());
      })
    );

    const finalRows = sortColKey ? sortRows(filtered, sortColKey, sortDir) : filtered;

    setFilteredData(finalRows);
  }, [columnFilters, data, columns, sortColKey, sortDir]);

  // update url when filters change
  useEffect(() => {
    if (columns.length === 0) {
      return;
    }

    const params = new URLSearchParams();

    for (const [key, value] of Object.entries(columnFilters)) {
      if (value) {
        params.set(key, value);
      }
    }

    window.history.replaceState(null, '', '?' + params.toString());
  }, [columnFilters, columns]);

  // define widths for columns based on schema config
  const customWidths: Record<string, string> = {};
    for (const key of Object.keys(columnSchema)) {
      if (columnSchema[key]?.width) {
        customWidths[key] = columnSchema[key].width;
      }
    }

  // handle the filter change on a column based on the search input and record the search interaction
  const handleColumnFilterChange = (colKey: string, value: string) => {
    const nextFilters: Record<string, string> = {
      ...columnFilters,
      [colKey]: value,
    };

    setColumnFilters(nextFilters);

    const trimmed = value.trim();
    if (!trimmed) {
      return;
    }

    const nonEmptyFilterCount = Object.values(nextFilters).filter(
      (v) => v && v.trim() !== ""
    ).length;

    if (backendAvailable) {
      const isMulti = nonEmptyFilterCount > 1;

      const matchedValues = getColumnMatches(colKey, value, data);

      const lowerSearch = trimmed.toLowerCase();
      const hasExactMatch = matchedValues.some(
        (m) => m.toLowerCase() === lowerSearch
      );
      const isPartial = !hasExactMatch;

      const isFromURL = false; 

      recordColumnSearch(
        columnIds[colKey],
        value,
        matchedValues,
        isPartial,
        isMulti,
        isFromURL
      );
    }
  };

  // fill the add row footer's lists when it opens
  useEffect(() => {
    if (isAddingRow && backendAvailable) {
      loadRowOptions();
    }
  }, [isAddingRow, backendAvailable]);

  // determine if all required fields for adding a new row are filled and valid
  const allFieldsFilled = React.useMemo(() => {
    if (!Object.keys(columnSchema).length || !Object.keys(newRowData).length) return false;

    return Object.keys(columnSchema).every((key) => {
      const colType = columnSchema[key].type;
      const val = newRowData[key];

      if (colType === 'string[]') {
        return Array.isArray(val) && val.length > 0;
      } 
      else {
        return typeof val === 'string' && val.trim() !== '';
      }
    });
  }, [columnSchema, newRowData]);

  // determine if the delete comment is filled or not
  const isDeleteCommentFilled = React.useMemo(() => {
    return deleteComment.trim() !== "";
  }, [deleteComment]);

  // a list-only column's list comes from the server, so new rows can only choose what's allowed
  const loadRowOptions = () => {
    for (const [colKey, config] of Object.entries(columnSchema)) {
      const id = columnIds[colKey];
      if (!id || config.edit === "free_text") {
        continue;
      }

      getColumnValues(id)
        .then((res) => setOptionsLists((prev) => ({ ...prev, [colKey]: res.values })))
        .catch((err) => console.error(`Failed to load values for ${colKey}:`, err));
    }
  };

  // open the panel when a cell is activated
  const onCellEditorActivated = (cell: Item) => {
    const [col, row] = cell;
    const rowObj = filteredData[row];
    if (!rowObj) {
      return;
    }

    setPanelCell({ idRow: Number(rowObj["idRow"]), colKey: columns[col].id as string });
  };

  // keep the grid showing what the panel saved or loaded
  const handleCellChanged = (idRow: number, colKey: string, values: string[]) => {
    const isList = columnSchema[colKey]?.type === "string[]";
    const next = isList ? values : (values[0] ?? "");

    // a real change moves the cell's provenance icon; the panel also calls this just to sync on open
    const shown = data.find((r) => Number(r["idRow"]) === idRow)?.[colKey];
    if (backendAvailable && JSON.stringify(shown) !== JSON.stringify(next)) refreshProvenance();

    setData((prev) => {
      const index = prev.findIndex((r) => Number(r["idRow"]) === idRow);
      if (index < 0) {
        return prev;
      }

      const existing = prev[index][colKey];
      if (JSON.stringify(existing) === JSON.stringify(next)) {
        return prev;
      }

      const updated = [...prev];
      updated[index] = { ...prev[index], [colKey]: next };
      return updated;
    });
  };

  // handle when the grid selection changes by recording the cell click interaction if a cell is selected and updating the grid selection state
  const onGridSelectionChange = (newSelection: GridSelection) => {
    const cell = newSelection.current?.cell;

    if (cell && backendAvailable) {
      const [col, row] = cell;
      const colKey = columns[col].id as string;
      const rowObj = filteredData[row];

      if (rowObj) {
        const cellVal = rowObj[colKey];
        const normalizedCellVal = Array.isArray(cellVal) ? cellVal.join(", ") : cellVal;
        const rowId = Number(rowObj["idRow"]);
        const columnId = columnIds[colKey];
        recordCellClick(columnId, rowId, normalizedCellVal);
      }
    }

    // an open panel follows the selected cell, so people can move through a column without reopening it
    if (cell && panelCell) {
      const [col, row] = cell;
      const rowObj = filteredData[row];
      if (rowObj) {
        setPanelCell({ idRow: Number(rowObj["idRow"]), colKey: columns[col].id as string });
      }
    }

    setGridSelection(newSelection);
  };

  // handle deleting a row by showing the delete confirmation footer if a row is selected or a cell is selected, and showing an alert if no row or cell is selected
  const handleDeleteRow = () => {
    if (!backendAvailable) {
      showDowntimeMessage();
      return;
    }

    let selectedRows: ColumnData[] = [];

    if (gridSelection.rows.length > 0) {
      const selectedRowIndices = gridSelection.rows.toArray();
      selectedRows = selectedRowIndices
        .map((index) => filteredData[index])
        .filter(Boolean);
    } 
    else if (gridSelection.current?.cell) {
      const [, row] = gridSelection.current.cell;
      const rowData = filteredData[row];
      if (rowData) {
        selectedRows = [rowData];
      }
    }

    if (selectedRows.length === 0) {
      setAlertSnackbarOpen(true);
      setIsDeletingRow(false);
      return;
    }

    setPendingDeleteRows(selectedRows);
    setDeleteComment("");
    setIsDeletingRow(true);
    setIsAddingRow(false);
  };

  // handle confirming the deletion of a row by updating the data and filtered data states to remove the deleted row, resetting the grid selection, recording the delete interaction with the provided comment, and showing a snackbar confirming the contribution
  const handleDeleteRowConfirm = () => {
    if (!backendAvailable) {
      showDowntimeMessage();
      return;
    }

    if (!isDeleteCommentFilled) {
      return;
    }
    if (pendingDeleteRows.length === 0) {
      setIsDeletingRow(false);
      setDeleteComment("");
      return;
    }

    setData((prev) => prev.filter((row) => !pendingDeleteRows.includes(row)));
    setFilteredData((prev) => prev.filter((row) => !pendingDeleteRows.includes(row)));

    setGridSelection({
      current: undefined,
      rows: CompactSelection.empty(),
      columns: CompactSelection.empty(),
    });

    // only delete one row at a time for now
    const rowObj = pendingDeleteRows[0];
    const rowId = Number(rowObj["idRow"]);
    deleteRow(rowId, deleteComment).catch((err) => console.error("Failed to delete row:", err));

    if (panelCell?.idRow === rowId) {
      setPanelCell(null);
    }

    setIsDeletingRow(false);
    setDeleteComment("");
    setPendingDeleteRows([]);

    setContributionSnackbarOpen(true);
  };

  // handle canceling the deletion of a row by resetting the relevant state
  const handleDeleteRowCancel = () => {
    setIsDeletingRow(false);
    setDeleteComment("");
    setPendingDeleteRows([]);
  };

  // handle confirming the addition of a row by validating that all required fields are filled, sending the add row interaction data to the backend to be added to the database and getting back the new row id, updating the data and filtered data states to include the new row, resetting the new row form, and showing a snackbar confirming the contribution
  const handleAddRowConfirm = () => {
    if (!backendAvailable) {
      showDowntimeMessage();
      return;
    }

    if (!allFieldsFilled) {
      return;
    }

    const values: Record<number, string[]> = {};
    for (const col of columns) {
      const colKey = col.id as string;
      const rawValue = newRowData[colKey];
      values[columnIds[colKey]] = Array.isArray(rawValue) ? rawValue : [String(rawValue ?? "")];
    }

    createRow(values)
      .then((res) => {
        if (!res.ok || !res.body?.idRow) {
          setRowError(res.body?.error ?? "That row couldn't be added.");
          return;
        }

        const rowToAdd: ColumnData = {
          ...newRowData,
          idRow: String(res.body.idRow),
        };

        setData((prev) => [...prev, rowToAdd]);

        const resetObj: ColumnData = {};
        for (const key of Object.keys(columnSchema)) {
          resetObj[key] = columnSchema[key].type === "string[]" ? [] : "";
        }

        setNewRowData(resetObj);
        setIsAddingRow(false);

        setContributionSnackbarOpen(true);
      })
      .catch((err) => {
        console.error("Failed to add row:", err);
        setRowError("That row couldn't be added. Please try again.");
      });
  };

  // handle sorting when a column header is clicked by updating the sort column and direction state
  const handleHeaderSort = (colKey: string) => {
    const nextDir: SortDir = sortColKey === colKey && sortDir === "asc" ? "desc" : "asc";

    setSortColKey(colKey);
    setSortDir(nextDir);

    if (backendAvailable && columnIds[colKey]) {
      recordSort(columnIds[colKey], nextDir);
    }
  };

  const showDowntimeMessage = () => {
    setFlashDowntimeMessage(true);

    setTimeout(() => {
      setFlashDowntimeMessage(false);
    }, 600);
  };

  // get the label for the current dataset to show in the UI
  const datasetLabel = datasetLabels[dataset];

  // the row open in the panel, named by its first column
  const panelRow = panelCell ? data.find((r) => Number(r["idRow"]) === panelCell.idRow) : undefined;
  const firstColumn = columns[0]?.id as string | undefined;
  const firstValue = panelRow && firstColumn ? panelRow[firstColumn] : "";
  const panelRowLabel = (Array.isArray(firstValue) ? firstValue.join(", ") : firstValue) || `Row ${panelCell?.idRow}`;
  const panelValue = panelRow && panelCell ? panelRow[panelCell.colKey] : "";
  const panelFallback = Array.isArray(panelValue) ? panelValue : panelValue ? [panelValue] : [];

  // render the app with the action buttons at the top, filter bar below that if there are columns, the data grid taking up the rest of the space, and various modals and snackbars as needed
  return (
    <ThemeProvider theme={theme}>
    <div className="App" style={{ display: "flex", flexDirection: "column", height: "100vh" }}>
      <div ref={topBarRef}>
      <ActionButtons
        backendAvailable={backendAvailable}
        flashDowntimeMessage={flashDowntimeMessage}
        showDowntimeMessage={showDowntimeMessage}
        datasetLabel={datasetLabel}
        handleHomePage={() => handleHomePage(base)}
        handleData={() => handleData(base, dataset)}
        handleEditHistory={() => handleEditHistory(base, dataset)}
        setIsAddingRow={setIsAddingRow}
        handleDeleteRow={handleDeleteRow}
        setIsDeletingRow={setIsDeletingRow}
        showProvenanceKey
        showAdminInKey={[...provenance.values()].some((kinds) => kinds.includes("system"))}
      />
      </div>

      {columns.length > 0 ? (
        <FilterBar
          columns={columns}
          columnFilters={columnFilters}
          handleColumnFilterChange={handleColumnFilterChange}
          columnWidths={customWidths}
        />
      ) : (
        <div></div>
      )}

      <div className="grid-container" style={{ flexGrow: 1 }}>
        <DataGridWrapper
          columns={columns}
          filteredData={filteredData}
          onCellEditorActivated={onCellEditorActivated}
          gridSelection={gridSelection}
          onGridSelectionChange={onGridSelectionChange}
          gridWidth={gridWidth}
          columnSchema={columnSchema}

          onHeaderSort={handleHeaderSort}
          sortColKey={sortColKey}
          sortDir={sortDir}
          gridRef={gridRef}
          provenance={provenance}
        />
      </div>

      {panelCell && columnSchema[panelCell.colKey] && columnIds[panelCell.colKey] && (
        <CellPanel
          idRow={panelCell.idRow}
          idColumn={columnIds[panelCell.colKey]}
          colKey={panelCell.colKey}
          rowLabel={panelRowLabel}
          searchQuery={buildRowSearchQuery(panelRow, columnSchema, panelCell.colKey)}
          config={columnSchema[panelCell.colKey]}
          fallbackValues={panelFallback}
          backendAvailable={backendAvailable}
          windowWidth={gridWidth}
          topOffset={topBarHeight}
          onClose={() => setPanelCell(null)}
          onCellChanged={handleCellChanged}
        />
      )}

      <Snackbar
        open={rowError !== ""}
        autoHideDuration={6000}
        onClose={() => setRowError("")}
      >
        <Alert onClose={() => setRowError("")} severity="warning">
          {rowError}
        </Alert>
      </Snackbar>

      <Snackbar
        open={alertSnackbarOpen}
        autoHideDuration={5000}
        onClose={() => handleAlertSnackbarClose(setAlertSnackbarOpen)}
      >
        <Alert
          onClose={() => handleAlertSnackbarClose(setAlertSnackbarOpen)}
          severity="warning"
        >
          Please select a cell or row first.
        </Alert>
      </Snackbar>

      <Snackbar
        open={contributionSnackbarOpen}
        autoHideDuration={5000}
        onClose={() => handleContributionSnackbarClose(setContributionSnackbarOpen)}
      >
        <Alert
          onClose={() => handleContributionSnackbarClose(setContributionSnackbarOpen)}
          severity="success"
          sx={{
            backgroundColor: colors.blue,
            color: "#fff",
          }}
        >
          Thanks for contributing!
        </Alert>
      </Snackbar>

      {isAddingRow && backendAvailable && (
        <AddRowFooter
          columnKeys={Object.keys(columnSchema)}
          newRowData={newRowData}
          setNewRowData={setNewRowData}
          optionsLists={optionsLists}
          handleAddRowConfirm={handleAddRowConfirm}
          setIsAddingRow={setIsAddingRow}
          allFieldsFilled={allFieldsFilled}
          columnSchema={columnSchema}
        />
      )}

      {isDeletingRow && backendAvailable && (
        <DeleteRowFooter
          comment={deleteComment}
          setComment={setDeleteComment}
          handleDeleteRowConfirm={handleDeleteRowConfirm}
          onCancel={handleDeleteRowCancel}
          isCommentFilled={isDeleteCommentFilled}
        />
      )}
    </div>
    </ThemeProvider>
  );
}
