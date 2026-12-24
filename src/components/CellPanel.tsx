import React, { useEffect, useRef, useState } from "react";
import { Alert, Autocomplete, Button, IconButton, Snackbar, TextField, Tooltip } from "@mui/material";
import CloseIcon from "@mui/icons-material/Close";
import FlagOutlinedIcon from "@mui/icons-material/FlagOutlined";
import SearchIcon from "@mui/icons-material/Search";
import AutoAwesomeOutlinedIcon from "@mui/icons-material/AutoAwesomeOutlined";
import {
  postAIWish,
  recordAIRequest,
  recordEditCancel,
  recordWebSearch,
  type AIAutonomy,
  type ChangeSummary,
} from "../lib/interactions";
import { googleSearchUrl } from "../lib/webSearch";
import { describeProvenance, type Provenance } from "../lib/provenance";
import PersonOutlineIcon from "@mui/icons-material/PersonOutline";
import SmartToyOutlinedIcon from "@mui/icons-material/SmartToyOutlined";
import HistoryIcon from "@mui/icons-material/History";
import SettingsOutlinedIcon from "@mui/icons-material/SettingsOutlined";
import HelpOutlineIcon from "@mui/icons-material/HelpOutline";
import type { ColumnConfig } from "../interfaces/ColumnData";
import { colors, monoFont } from "../config/theme";
import {
  getCell,
  getColumnValues,
  postEdit,
  postFlag,
  type CellInfo,
  type EditBody,
  type Reviewer,
  type ValueLine,
} from "../lib/edits";


// below this width there's no room beside the grid, so the panel becomes a sheet from the bottom
const narrowWidth = 700;

// what a flag is about: its row, its cell, or one value in the cell
type FlagTarget = { label: string; wholeRow?: boolean; idCellValue?: number };

interface CellPanelProps {
  idRow: number;
  idColumn: number;
  colKey: string;
  rowLabel: string;
  // a web search for this row's info, built from the dataset's identifying columns; empty hides the button
  searchQuery: string;
  config: ColumnConfig;
  // shown when the backend is down, so the panel can still show what's in the csv
  fallbackValues: string[];
  backendAvailable: boolean;
  windowWidth: number;
  // how far down the page the panel starts when it sits beside the grid: below the top bar
  topOffset?: number;
  onClose: () => void;
  onCellChanged: (idRow: number, colKey: string, values: string[]) => void;
}

// component for the cell panel - one place to see, edit, and flag a cell's values. Every change saves right
// away, so each action is one logged interaction, and a brief undo covers misclicks.
const CellPanel: React.FC<CellPanelProps> = ({
  idRow,
  idColumn,
  colKey,
  rowLabel,
  searchQuery,
  config,
  fallbackValues,
  backendAvailable,
  windowWidth,
  topOffset = 0,
  onClose,
  onCellChanged,
}) => {
  const isMulti = config.type === "string[]";
  const editType = config.edit ?? (isMulti ? "multi_select_free_text" : "free_text");
  const isListOnly = editType === "dropdown" || editType === "multi_select";
  const wantsSuggestions = editType !== "free_text";

  const [cell, setCell] = useState<CellInfo | null>(null);
  const [options, setOptions] = useState<string[]>([]);
  const [error, setError] = useState<string>("");
  const [draft, setDraft] = useState<string>("");
  const [search, setSearch] = useState<string>("");
  // the multi-value line being fixed in place
  const [editingLine, setEditingLine] = useState<ValueLine | null>(null);
  const [lineDraft, setLineDraft] = useState<string>("");
  const [flagTarget, setFlagTarget] = useState<FlagTarget | null>(null);
  const [flagReason, setFlagReason] = useState<string>("");
  const [flagSource, setFlagSource] = useState<string>("");
  // empty until the person picks one: there is no default
  const [flagReviewer, setFlagReviewer] = useState<Reviewer | "">("");
  // the Ask AI placeholder: the assistant isn't built, so it asks how people would want it to work
  const [aiOpen, setAiOpen] = useState(false);
  const [aiWant, setAiWant] = useState("");
  const [aiAutonomy, setAiAutonomy] = useState<AIAutonomy | "">("");
  const [aiWhy, setAiWhy] = useState("");
  const [aiSent, setAiSent] = useState(false);
  // a change waiting to be confirmed: nothing is saved until the person confirms, so a stray click can't
  // change a value. Each confirm is still one edit, with the brief undo after it
  const [pending, setPending] = useState<{
    message: string;
    change: ChangeSummary;
    body: Omit<EditBody, "idRow" | "idColumn">;
    makeUndo?: (after: CellInfo) => Omit<EditBody, "idRow" | "idColumn"> | null;
  } | null>(null);
  const [flagSent, setFlagSent] = useState<string>("");
  const [undo, setUndo] = useState<EditBody | null>(null);
  const saving = useRef(false);
  // the waiting change and its cell, so one left behind when the panel closes or moves can still be logged
  const pendingRef = useRef<{ idRow: number; idColumn: number; change: ChangeSummary } | null>(null);
  useEffect(() => {
    return () => {
      const left = pendingRef.current;
      if (left) recordEditCancel(left.idRow, left.idColumn, left.change, "closed");
      pendingRef.current = null;
    };
  }, [idRow, idColumn]);
  const inputRef = useRef<HTMLInputElement>(null);

  // load the cell whenever the panel moves to a different one
  useEffect(() => {
    let cancelled = false;

    setCell(null);
    setError("");
    setEditingLine(null);
    setPending(null);
    pendingRef.current = null; // a change left behind on a cell move was already logged as closed
    setFlagTarget(null);
    setFlagReason("");
    setFlagSource("");
    setFlagReviewer("");
    setFlagSent("");
    setAiOpen(false);
    setAiSent(false);
    setSearch("");
    setDraft(isMulti ? "" : (fallbackValues[0] ?? ""));

    if (!backendAvailable) {
      return;
    }

    getCell(idRow, idColumn)
      .then((loaded) => {
        if (cancelled) return;
        setCell(loaded);
        if (!isMulti) {
          setDraft(loaded.current[0]?.value ?? "");
        }
        // the csv can be a little behind, so the grid catches up with what's really there
        onCellChanged(
          idRow,
          colKey,
          loaded.current.map((line) => line.value),
        );
      })
      .catch((err) => {
        console.error("Failed to load cell:", err);
        if (!cancelled) setError("Couldn't load this cell.");
      });

    if (wantsSuggestions) {
      getColumnValues(idColumn)
        .then((res) => {
          if (!cancelled) setOptions(res.values);
        })
        .catch((err) => console.error("Failed to load column values:", err));
    } else {
      setOptions([]);
    }

    return () => {
      cancelled = true;
    };
  }, [idRow, idColumn, backendAvailable]);

  // the cursor is ready as soon as the panel opens
  useEffect(() => {
    inputRef.current?.focus();
    inputRef.current?.select();
  }, [idRow, idColumn, cell === null]);

  // send one change, and work out how to undo it from the cell before and after
  const save = async (
    body: Omit<EditBody, "idRow" | "idColumn">,
    makeUndo?: (after: CellInfo) => Omit<EditBody, "idRow" | "idColumn"> | null,
  ) => {
    if (saving.current) return;
    saving.current = true;
    setError("");

    try {
      const res = await postEdit({ idRow, idColumn, ...body });

      if (res.body?.cell) {
        const after = res.body.cell;
        setCell(after);
        if (!isMulti) setDraft(after.current[0]?.value ?? "");
        onCellChanged(
          idRow,
          colKey,
          after.current.map((line) => line.value),
        );
      }

      if (!res.ok) {
        setError(res.body?.error ?? "That couldn't be saved.");
        return;
      }

      setSearch("");
      if (res.body.changed && res.body.idEdit && makeUndo && res.body.cell && !body.undoOf) {
        const inverse = makeUndo(res.body.cell);
        setUndo(inverse ? { idRow, idColumn, ...inverse, undoOf: res.body.idEdit } : null);
      } else {
        setUndo(null);
      }
    } catch (err) {
      console.error("Failed to save edit:", err);
      setError("That couldn't be saved. Please try again.");
    } finally {
      saving.current = false;
    }
  };

  // stage a change for the person to confirm
  const requestSave = (
    message: string,
    change: ChangeSummary,
    body: Omit<EditBody, "idRow" | "idColumn">,
    makeUndo?: (after: CellInfo) => Omit<EditBody, "idRow" | "idColumn"> | null,
  ) => {
    setError("");
    // a second click before confirming replaces the first change, which is logged as not saved
    if (pending) recordEditCancel(idRow, idColumn, pending.change, "replaced");
    setPending({ message, change, body, makeUndo });
    pendingRef.current = { idRow, idColumn, change };
  };

  const confirmPending = () => {
    if (!pending) return;
    const { body, makeUndo } = pending;
    setPending(null);
    pendingRef.current = null;
    if (isMulti) setDraft("");
    save(body, makeUndo);
  };

  const cancelPending = () => {
    if (pending) recordEditCancel(idRow, idColumn, pending.change, "cancel");
    setPending(null);
    pendingRef.current = null;
    if (!isMulti) setDraft(currentSingle);
  };

  const currentSingle = cell?.current[0]?.value ?? "";

  // set a single-value cell; the server refuses it if the cell changed since it was loaded
  const saveSingle = (raw: string) => {
    const value = raw.trim();
    if (value === currentSingle) return;

    const previous = currentSingle;
    const message =
      value === ""
        ? `Clear ${colKey} (now "${previous}")?`
        : previous
          ? `Change ${colKey} from "${previous}" to "${value}"?`
          : `Set ${colKey} to "${value}"?`;
    const change: ChangeSummary = value === "" ? { action: "clear", from: previous } : { action: "set", value, from: previous };
    requestSave(message, change, value === "" ? { remove: true, seen: previous } : { value, seen: previous }, () =>
      previous ? { value: previous } : { remove: true },
    );
  };

  const addValue = (raw: string) => {
    const value = raw.trim();
    if (!value) return;

    requestSave(`Add "${value}" to ${colKey}?`, { action: "add", value }, { value }, (after) => {
      const line = after.current.find((l) => l.value.toLowerCase() === value.toLowerCase());
      return line ? { target: line.idCellValue, remove: true } : null;
    });
  };

  const removeValue = (line: ValueLine) => {
    requestSave(`Remove "${line.value}" from ${colKey}?`, { action: "remove", value: line.value }, { target: line.idCellValue, remove: true }, () => ({
      value: line.value,
    }));
  };

  // fix one value in a multi-value cell; this is one edit, recorded as replacing the old value
  const replaceValue = (line: ValueLine, raw: string) => {
    const value = raw.trim();
    setEditingLine(null);
    if (!value || value === line.value) return;

    requestSave(`Change "${line.value}" to "${value}"?`, { action: "replace", value, from: line.value }, { target: line.idCellValue, value }, (after) => {
      const added = after.current.find((l) => l.value.toLowerCase() === value.toLowerCase());
      return added ? { target: added.idCellValue, value: line.value } : null;
    });
  };

  // one click on an earlier value: switches a single-value cell back, or adds it back to a multi-value cell
  const restore = (line: ValueLine) => {
    if (isMulti) {
      addValue(line.value);
    } else {
      saveSingle(line.value);
    }
  };

  const openFlag = (target: FlagTarget) => {
    setFlagTarget(target);
    setFlagReason("");
    setFlagSource("");
    setFlagReviewer("");
    setFlagSent("");
    setError("");
  };

  const submitFlag = async () => {
    if (!flagTarget || !flagReason.trim() || !flagReviewer) return;

    try {
      const res = await postFlag({
        idRow,
        idColumn: flagTarget.wholeRow ? undefined : idColumn,
        idCellValue: flagTarget.idCellValue,
        reason: flagReason.trim(),
        source: flagSource.trim() || undefined,
        reviewer: flagReviewer,
      });
      if (!res.ok) {
        setError(res.body?.error ?? "That flag couldn't be sent.");
        return;
      }
      setFlagTarget(null);
      setFlagSent("Thanks. A public conversation will open on GitHub shortly.");
      setCell(await getCell(idRow, idColumn));
    } catch (err) {
      console.error("Failed to flag:", err);
      setError("That flag couldn't be sent. Please try again.");
    }
  };

  const flagButton = (target: FlagTarget) => (
    <Tooltip title={`Flag ${target.label}`} arrow>
      <Button
        size="small"
        variant="outlined"
        aria-label={`Flag ${target.label}`}
        disabled={!backendAvailable}
        onClick={() => openFlag(target)}
        startIcon={flagIcon}
        sx={flagButtonSx}
      >
        Flag
      </Button>
    </Tooltip>
  );

  const heading = (text: string) => (
    <div
      style={{
        fontSize: 12,
        fontWeight: 600,
        color: colors.textMuted,
        margin: "14px 0 4px",
      }}
    >
      {text}
    </div>
  );

  const current =
    cell?.current ??
    fallbackValues.map((value, i) => ({
      idCellValue: -i,
      value,
      isAllowed: true,
    }));

  // list-only columns: choose from the list, one click saves
  const renderList = () => {
    const needle = search.trim().toLowerCase();
    const chosen = new Set(current.map((line) => line.value));
    // values no longer on the list still show, since the cell holds them
    const all = Array.from(new Set([...current.map((line) => line.value), ...options]));
    const shown = all
      .filter((value) => !needle || value.toLowerCase().includes(needle))
      .sort((a, b) => Number(chosen.has(b)) - Number(chosen.has(a)) || a.localeCompare(b));

    return (
      <>
        <TextField
          inputRef={inputRef}
          size="small"
          fullWidth
          placeholder={`Search ${colKey}…`}
          value={search}
          disabled={!backendAvailable}
          onChange={(e) => setSearch(e.target.value)}
          sx={inputSx}
        />
        <div role="listbox" aria-label={colKey} style={listboxStyle}>
          {shown.map((value) => {
            const line = current.find((l) => l.value === value);
            const isChosen = chosen.has(value);
            return (
              <div key={value} style={{ display: "flex", alignItems: "center", gap: 4 }}>
                <button
                  type="button"
                  role="option"
                  aria-selected={isChosen}
                  disabled={!backendAvailable}
                  onClick={() => {
                    if (!isMulti) {
                      saveSingle(isChosen ? "" : value);
                    } else if (isChosen && line) {
                      removeValue(line);
                    } else {
                      addValue(value);
                    }
                  }}
                  style={{ ...optionStyle, fontWeight: isChosen ? 600 : 400 }}
                >
                  <span aria-hidden="true" style={{ flexShrink: 0, marginRight: 8, color: colors.blueText }}>
                    {isMulti ? (isChosen ? "☑" : "☐") : isChosen ? "●" : "○"}
                  </span>
                  {/* its own box, so a long name wraps beside the marker, not under it */}
                  <span style={{ minWidth: 0 }}>{value}</span>
                </button>
                {isChosen &&
                  line &&
                  flagButton({
                    label: `"${value}"`,
                    idCellValue: line.idCellValue,
                  })}
              </div>
            );
          })}
          {shown.length === 0 && (
            <div style={{ fontSize: 12, color: colors.textMuted, padding: 6 }}>
              {options.length === 0 ? "Loading…" : "Not on this column's list. Flag this cell if something is missing."}
            </div>
          )}
        </div>
      </>
    );
  };

  // free text with one value: type and press Enter
  const renderSingleInput = () => (
    <Autocomplete
      freeSolo
      disableClearable={false}
      // show that there are suggestions, and open them on focus, not only once typing starts
      forcePopupIcon={options.length > 0}
      openOnFocus
      options={options}
      inputValue={draft}
      // the saved value, not the draft: the component only reports a change when they differ
      value={currentSingle}
      disabled={!backendAvailable}
      onInputChange={(_, value) => setDraft(value)}
      onChange={(_, value) => saveSingle(value ?? "")}
      filterOptions={(all, state) => {
        const needle = state.inputValue.trim().toLowerCase();
        // the box starts with the saved value in it: that isn't a search, so show every suggestion
        const isSearch = needle !== "" && needle !== currentSingle.trim().toLowerCase();
        return (isSearch ? all.filter((o) => o.toLowerCase().includes(needle)) : all).slice(0, 100);
      }}
      renderInput={(params) => (
        <TextField
          {...params}
          inputRef={inputRef}
          size="small"
          placeholder={options.length > 0 ? `Search or enter ${colKey}…` : `Enter ${colKey}…`}
          helperText={
            options.length > 0
              ? "Pick a suggestion, or type a new value and press Enter, then confirm"
              : "Press Enter, then confirm"
          }
          sx={inputSx}
          onBlur={() => setDraft(currentSingle)}
          onKeyDown={(e) => {
            // the component ignores Enter on an empty box, but that's how a cell gets cleared
            if (e.key === "Enter" && draft.trim() === "") saveSingle("");
          }}
        />
      )}
    />
  );

  // free text with many values: each value can be fixed, removed, or flagged, and the box adds another
  const renderMultiInput = () => (
    <>
      <div style={{ display: "flex", flexWrap: "wrap", gap: 6, marginBottom: 8 }}>
        {current.map((line) =>
          editingLine?.idCellValue === line.idCellValue ? (
            <TextField
              key={line.idCellValue}
              autoFocus
              size="small"
              value={lineDraft}
              onChange={(e) => setLineDraft(e.target.value)}
              onBlur={() => setEditingLine(null)}
              onKeyDown={(e) => {
                if (e.key === "Enter") replaceValue(line, lineDraft);
                if (e.key === "Escape") setEditingLine(null);
              }}
              sx={inputSx}
            />
          ) : (
            <span key={line.idCellValue} style={chipStyle}>
              <button
                type="button"
                title="Click to fix this value"
                disabled={!backendAvailable}
                onClick={() => {
                  setEditingLine(line);
                  setLineDraft(line.value);
                }}
                style={chipTextStyle}
              >
                {line.value}
              </button>
              <Tooltip title={`Remove "${line.value}"`} arrow>
                <IconButton
                  size="small"
                  aria-label={`Remove ${line.value}`}
                  disabled={!backendAvailable}
                  onClick={() => removeValue(line)}
                  sx={{ padding: "2px" }}
                >
                  <CloseIcon sx={{ fontSize: 14 }} />
                </IconButton>
              </Tooltip>
              {flagButton({
                label: `"${line.value}"`,
                idCellValue: line.idCellValue,
              })}
            </span>
          ),
        )}
      </div>
      <Autocomplete
        freeSolo
        options={options.filter((o) => !current.some((line) => line.value === o))}
        inputValue={draft}
        value={null as string | null}
        disabled={!backendAvailable}
        blurOnSelect={false}
        onInputChange={(_, value, reason) => {
          if (reason !== "reset") setDraft(value);
        }}
        onChange={(_, value) => {
          if (value) addValue(value);
        }}
        filterOptions={(all, state) => {
          const needle = state.inputValue.trim().toLowerCase();
          return (needle ? all.filter((o) => o.toLowerCase().includes(needle)) : all).slice(0, 100);
        }}
        renderInput={(params) => (
          <TextField {...params} inputRef={inputRef} size="small" placeholder="Type to add…" sx={inputSx} />
        )}
      />
    </>
  );

  const isNarrow = windowWidth < narrowWidth;
  const placement: React.CSSProperties = isNarrow
    ? {
        left: 0,
        right: 0,
        bottom: 0,
        maxHeight: "70vh",
        borderTop: `1px solid ${colors.border}`,
      }
    : {
        right: 0,
        top: topOffset,
        bottom: 0,
        width: 340,
        borderLeft: `1px solid ${colors.border}`,
      };

  return (
    <aside aria-label={`Edit ${colKey}`} style={{ ...panelStyle, ...placement }}>
      {/* the editor scrolls on its own, so the section pinned below it stays put as values change */}
      <div style={panelBodyStyle}>
        <div style={{ display: "flex", alignItems: "flex-start", gap: 8 }}>
          <div
            style={{
              flex: 1,
              minWidth: 0,
              fontSize: 14,
              fontWeight: 600,
              overflowWrap: "anywhere",
            }}
          >
            {rowLabel} · {colKey}
          </div>
          <Tooltip title="Close" arrow>
            <IconButton size="small" aria-label="Close" onClick={onClose} sx={{ padding: "2px" }}>
              <CloseIcon fontSize="small" />
            </IconButton>
          </Tooltip>
        </div>

        <div style={{ display: "flex", flexWrap: "wrap", gap: 6, marginTop: 8 }}>
        {searchQuery && (
          <Tooltip title={`Opens a Google search for: ${searchQuery}`} arrow>
            <Button
              size="small"
              variant="outlined"
              component="a"
              href={googleSearchUrl(searchQuery)}
              target="_blank"
              rel="noopener noreferrer"
              startIcon={<SearchIcon sx={{ fontSize: "14px !important" }} />}
              onClick={() => recordWebSearch(idRow, idColumn, searchQuery)}
              sx={toolButtonSx}
            >
              Search Google
            </Button>
          </Tooltip>
        )}
          <Button
            size="small"
            variant="outlined"
            aria-expanded={aiOpen}
            startIcon={<AutoAwesomeOutlinedIcon sx={{ fontSize: "14px !important" }} />}
            onClick={() => {
              if (!aiOpen) recordAIRequest(idRow, idColumn);
              setAiOpen(!aiOpen);
            }}
            sx={toolButtonSx}
          >
            Ask AI
          </Button>
        </div>

        {aiOpen && (aiSent ? (
          <div style={{ ...aiBoxStyle, color: colors.success }}>
            Thank you. Your answers will shape how AI help works in Drafty.
          </div>
        ) : (
          <form
            style={aiBoxStyle}
            onSubmit={async (e) => {
              e.preventDefault();
              const res = await postAIWish(idRow, idColumn, {
                want: aiWant.trim(),
                autonomy: aiAutonomy || undefined,
                why: aiWhy.trim(),
                edit: editType,
              }).catch(() => null);
              if (!res?.ok) {
                setError(res?.body?.error ?? "Your answers couldn't be sent. Please try again.");
                return;
              }
              setAiWant("");
              setAiAutonomy("");
              setAiWhy("");
              setAiSent(true);
            }}
          >
            <div style={{ fontSize: 12, marginBottom: 8 }}>
              AI help isn't built yet. We're designing it now, and your answers will shape it.
            </div>

            <label htmlFor="ai-want" style={aiQuestionStyle}>
              What would you want an AI assistant to do with this cell?
            </label>
            <TextField
              id="ai-want"
              multiline
              minRows={2}
              size="small"
              fullWidth
              value={aiWant}
              onChange={(e) => setAiWant(e.target.value)}
              inputProps={{ maxLength: 2000 }}
              sx={inputSx}
            />

            <div id="ai-autonomy-label" style={{ ...aiQuestionStyle, marginTop: 10 }}>
              How much should autonomy should it have?
            </div>
            <div role="radiogroup" aria-labelledby="ai-autonomy-label" style={{ display: "flex", flexDirection: "column", gap: 4 }}>
              {autonomyChoices.map(({ value, label }) => {
                const isPicked = aiAutonomy === value;
                return (
                  <Button
                    key={value}
                    size="small"
                    variant="outlined"
                    role="radio"
                    aria-checked={isPicked}
                    // a second click takes the answer back: this question is optional
                    onClick={() => setAiAutonomy(isPicked ? "" : value)}
                    sx={{ ...(isPicked ? pickedChoiceSx : choiceSx), justifyContent: "flex-start", textAlign: "left" }}
                  >
                    {label}
                  </Button>
                );
              })}
            </div>

            <label htmlFor="ai-why" style={{ ...aiQuestionStyle, marginTop: 10 }}>
              Anything else about how it should work with you?
            </label>
            <TextField
              id="ai-why"
              multiline
              minRows={2}
              size="small"
              fullWidth
              value={aiWhy}
              onChange={(e) => setAiWhy(e.target.value)}
              inputProps={{ maxLength: 2000 }}
              sx={inputSx}
            />

            <div style={{ fontSize: 11, color: colors.textMuted, margin: "6px 0" }}>
              Answers are saved anonymously for research.
            </div>
            <div style={{ display: "flex", gap: 8 }}>
              <Button
                type="submit"
                size="small"
                variant="outlined"
                disabled={!aiWant.trim() && !aiAutonomy && !aiWhy.trim()}
                sx={flagButtonSx}
              >
                Send
              </Button>
              <Button size="small" variant="outlined" onClick={() => setAiOpen(false)} sx={cancelButtonSx}>
                Cancel
              </Button>
            </div>
          </form>
        ))}

        {!backendAvailable && (
          <Alert severity="info" sx={{ marginTop: 1, fontFamily: monoFont, fontSize: 12 }}>
            Editing is paused while the database is down.
          </Alert>
        )}
        {error && (
          <Alert
            severity="warning"
            onClose={() => setError("")}
            sx={{ marginTop: 1, fontFamily: monoFont, fontSize: 12 }}
          >
            {error}
          </Alert>
        )}

        <div style={editorStyle}>
          {isListOnly ? renderList() : isMulti ? renderMultiInput() : renderSingleInput()}
        </div>
      </div>

      {/* pinned to the bottom of the panel: earlier values, flagging, and open flags */}
      <div style={panelFooterStyle}>
        {pending && (
          <div
            role="alertdialog"
            aria-label="Confirm this change"
            style={confirmBoxStyle}
            onKeyDown={(e) => {
              if (e.key === "Escape") cancelPending();
            }}
          >
            <div style={{ fontSize: 12, marginBottom: 8, overflowWrap: "anywhere" }}>{pending.message}</div>
            <div style={{ display: "flex", gap: 8 }}>
              {/* focused, so Enter confirms and Escape cancels */}
              <Button autoFocus size="small" variant="outlined" onClick={confirmPending} sx={pickedChoiceSx}>
                Confirm
              </Button>
              <Button size="small" variant="outlined" onClick={cancelPending} sx={cancelButtonSx}>
                Cancel
              </Button>
            </div>
          </div>
        )}
        {/* where each current value came from: always shown, the same way for every kind of contributor */}
        {/* hidden when the server didn't say, e.g. an older backend, rather than calling everything unknown */}
        {cell && cell.current.some((line) => line.addedBy) && (
          <>
            {heading(cell.current.length === 1 ? "Added by" : "Who added these values")}
            <ul style={provenanceListStyle}>
              {cell.current.map((line) => (
                <li key={line.idCellValue} style={provenanceItemStyle}>
                  {provenanceIcon(line.addedBy)}
                  <span style={{ minWidth: 0 }}>
                    {cell.current.length > 1 && <span style={{ color: colors.text }}>{line.value}: </span>}
                    {describeProvenance(line.addedBy)}
                    {line.madeCurrentBy && `; made current by ${describeProvenance(line.madeCurrentBy)}`}
                  </span>
                </li>
              ))}
            </ul>
          </>
        )}
        {cell && cell.earlier.length > 0 && (
          <>
            {heading("Previously suggested values...")}
            <div style={{ display: "flex", flexWrap: "wrap", gap: 6 }}>
              {/* alphabetical, ignoring case and accents, so a value is easy to find */}
              {[...cell.earlier]
                .sort((a, b) => a.value.localeCompare(b.value, undefined, { sensitivity: "base" }))
                .map((line) => (
                <Tooltip
                  key={line.idCellValue}
                  arrow
                  title={`${
                    line.isAllowed
                      ? isMulti
                        ? "Add this back"
                        : "Switch back to this"
                      : "No longer on this column's list"
                  }${line.addedBy ? `. Added by ${describeProvenance(line.addedBy)}` : ""}`}
                >
                  <span>
                    <button
                      type="button"
                      disabled={!line.isAllowed || !backendAvailable}
                      onClick={() => restore(line)}
                      style={earlierStyle}
                    >
                      {line.value}
                    </button>
                  </span>
                </Tooltip>
              ))}
            </div>
          </>
        )}

        {heading("Flag it for a discussion on GitHub.")}
        {/* 4px more room between the heading and its buttons */}
        <div style={{ display: "flex", gap: 8, paddingTop: 4 }}>
          <Button
            size="small"
            variant="outlined"
            disabled={!backendAvailable}
            onClick={() => openFlag({ label: "this cell" })}
            startIcon={flagIcon}
            sx={flagButtonSx}
          >
            Flag Cell
          </Button>
          <Button
            size="small"
            variant="outlined"
            disabled={!backendAvailable}
            onClick={() => openFlag({ label: "this row", wholeRow: true })}
            startIcon={flagIcon}
            sx={flagButtonSx}
          >
            Flag Row
          </Button>
        </div>

        {flagTarget && (
          <form
            onSubmit={(e) => {
              e.preventDefault();
              submitFlag();
            }}
            style={{ marginTop: 8 }}
          >
            <div style={{ fontSize: 12, marginBottom: 4 }}>Please describe what to check/fix about: {flagTarget.label}?</div>
            <TextField
              autoFocus
              multiline
              minRows={2}
              size="small"
              fullWidth
              value={flagReason}
              onChange={(e) => setFlagReason(e.target.value)}
              sx={inputSx}
            />
            <TextField
              size="small"
              fullWidth
              placeholder="Source link (optional)"
              value={flagSource}
              onChange={(e) => setFlagSource(e.target.value)}
              sx={{ ...inputSx, marginTop: 1 }}
            />
            <div id="flag-reviewer-label" style={{ fontSize: 12, margin: "10px 0 4px" }}>
              Who should review this?
            </div>
            <div role="radiogroup" aria-labelledby="flag-reviewer-label" style={{ display: "flex", gap: 6 }}>
              {reviewerChoices.map(({ value, label }) => {
                const isPicked = flagReviewer === value;
                return (
                  <Button
                    key={value}
                    size="small"
                    variant="outlined"
                    role="radio"
                    aria-checked={isPicked}
                    onClick={() => setFlagReviewer(value)}
                    sx={isPicked ? pickedChoiceSx : choiceSx}
                  >
                    {label}
                  </Button>
                );
              })}
            </div>
            <div style={{ fontSize: 11, color: colors.textMuted, margin: "6px 0" }}>
              This starts a public conversation on GitHub.
            </div>
            <div style={{ display: "flex", gap: 8 }}>
              <Button
                type="submit"
                size="small"
                variant="outlined"
                disabled={!flagReason.trim() || !flagReviewer}
                startIcon={flagIcon}
                sx={flagButtonSx}
              >
                Send flag to GitHub
              </Button>
              <Button size="small" variant="outlined" onClick={() => setFlagTarget(null)} sx={cancelButtonSx}>
                Cancel
              </Button>
            </div>
          </form>
        )}
        {flagSent && <div style={{ fontSize: 12, color: colors.success, marginTop: 8 }}>{flagSent}</div>}

        {cell && cell.flags.length > 0 && (
          <>
            {heading("Flags")}
            <ul style={{ margin: 0, padding: 0, listStyle: "none", fontSize: 12 }}>
              {cell.flags.map((flag) => (
                <li key={flag.idFlag} style={{ marginBottom: 4, overflowWrap: "anywhere" }}>
                  {flag.issueUrl ? (
                    <a href={flag.issueUrl} target="_blank" rel="noreferrer">
                      {flag.reason} ↗
                    </a>
                  ) : (
                    <span>{flag.reason} (conversation opening soon)</span>
                  )}
                </li>
              ))}
            </ul>
          </>
        )}
      </div>

      <Snackbar
        open={undo !== null}
        autoHideDuration={6000}
        onClose={(_, reason) => {
          if (reason !== "clickaway") setUndo(null);
        }}
        message="Saved"
        action={
          <Button
            size="small"
            sx={{
              color: colors.blueText,
              fontFamily: monoFont,
              textTransform: "none",
              textDecoration: "underline",
            }}
            onClick={() => {
              if (undo) {
                const { idRow: _row, idColumn: _col, ...inverse } = undo;
                setUndo(null);
                save(inverse);
              }
            }}
          >
            Undo
          </Button>
        }
      />
    </aside>
  );
};

const panelStyle: React.CSSProperties = {
  position: "fixed",
  zIndex: 900,
  boxSizing: "border-box",
  display: "flex",
  flexDirection: "column",
  overflow: "hidden",
  backgroundColor: colors.surface,
  color: colors.text,
  fontFamily: monoFont,
  textAlign: "left",
  boxShadow: "0 8px 24px rgba(0, 0, 0, 0.5)",
};

const panelBodyStyle: React.CSSProperties = {
  flex: "1 1 auto",
  minHeight: 0,
  display: "flex",
  flexDirection: "column",
  overflowY: "auto",
  padding: 14,
};

// the editor takes the rest of the body, so a list column's values fill the space above the pinned section
const editorStyle: React.CSSProperties = {
  flex: "1 1 auto",
  minHeight: 0,
  display: "flex",
  flexDirection: "column",
  marginTop: 10,
};

// the only scrolling part of a list column: it grows into the free space, and keeps a usable height on short screens
const listboxStyle: React.CSSProperties = {
  flex: "1 1 auto",
  minHeight: 120,
  overflowY: "auto",
  marginTop: 6,
};

const panelFooterStyle: React.CSSProperties = {
  flex: "0 0 auto",
  maxHeight: "50%",
  overflowY: "auto",
  padding: "0 14px 14px",
  borderTop: `1px solid ${colors.border}`,
  backgroundColor: colors.surface,
};

const optionStyle: React.CSSProperties = {
  display: "flex",
  alignItems: "flex-start",
  flex: 1,
  minWidth: 0,
  padding: "5px 6px",
  border: "none",
  borderRadius: 4,
  background: "transparent",
  color: "inherit",
  font: "inherit",
  fontSize: 13,
  textAlign: "left",
  cursor: "pointer",
  overflowWrap: "anywhere",
};

const chipStyle: React.CSSProperties = {
  display: "inline-flex",
  alignItems: "center",
  gap: 2,
  maxWidth: "100%",
  padding: "2px 4px 2px 8px",
  borderRadius: 12,
  backgroundColor: colors.blueSelected,
};

const chipTextStyle: React.CSSProperties = {
  padding: 0,
  border: "none",
  background: "transparent",
  color: "inherit",
  font: "inherit",
  fontSize: 13,
  cursor: "text",
  textAlign: "left",
  overflowWrap: "anywhere",
};

const earlierStyle: React.CSSProperties = {
  padding: "2px 8px",
  border: `1px solid ${colors.border}`,
  borderRadius: 12,
  background: colors.raised,
  color: "inherit",
  font: "inherit",
  fontSize: 12,
  cursor: "pointer",
  textAlign: "left",
  overflowWrap: "anywhere",
};

const inputSx = {
  "& .MuiInputBase-root": { fontFamily: monoFont, fontSize: 13 },
  "& .MuiFormHelperText-root": { fontFamily: monoFont, marginLeft: 0 },
};

const linkButtonSx = {
  fontFamily: monoFont,
  textTransform: "none",
  fontSize: 12,
  padding: "2px 4px",
  minWidth: 0,
};

// the three flag buttons (per value, this cell, this row) share one look: blue outline, rounded corners
const flagIcon = <FlagOutlinedIcon sx={{ fontSize: "14px !important" }} />;

const flagButtonSx = {
  ...linkButtonSx,
  padding: "1px 8px",
  lineHeight: 1.6,
  flexShrink: 0,
  color: colors.blueText,
  border: `1px solid ${colors.blueText}`,
  borderRadius: "6px",
  "&:hover": {
    border: `1px solid ${colors.blueText}`,
    backgroundColor: colors.blueTint,
  },
  "&.Mui-disabled": { color: colors.textFaint, borderColor: colors.border },
  "& .MuiButton-startIcon": { marginRight: "4px", marginLeft: 0 },
};

// the change waiting to be confirmed: outlined in the brand blue so it's the first thing seen
const confirmBoxStyle: React.CSSProperties = {
  marginTop: 12,
  padding: 10,
  border: `1px solid ${colors.blueText}`,
  borderRadius: 6,
  backgroundColor: colors.blueTint,
};

// one icon per kind of contributor, all the same size and color so none stands out
const provenanceIcon = (p?: Provenance) => {
  const sx = { fontSize: 14, flexShrink: 0, marginTop: "2px", color: colors.textMuted };
  if (p?.kind === "agent") return <SmartToyOutlinedIcon sx={sx} aria-hidden="true" />;
  if (p?.kind === "imported") return <HistoryIcon sx={sx} aria-hidden="true" />;
  if (p?.kind === "person") return <PersonOutlineIcon sx={sx} aria-hidden="true" />;
  if (p?.kind === "system") return <SettingsOutlinedIcon sx={sx} aria-hidden="true" />;
  return <HelpOutlineIcon sx={sx} aria-hidden="true" />;
};

const provenanceListStyle: React.CSSProperties = {
  margin: 0,
  padding: 0,
  listStyle: "none",
  display: "flex",
  flexDirection: "column",
  gap: 3,
};

const provenanceItemStyle: React.CSSProperties = {
  display: "flex",
  alignItems: "flex-start",
  gap: 6,
  fontSize: 12,
  color: colors.textMuted,
  overflowWrap: "anywhere",
};

// how much an AI assistant may do on its own, least to most; none is picked until the person picks one
const autonomyChoices: { value: AIAutonomy; label: string }[] = [
  { value: "answer", label: "Only answer my questions" },
  { value: "suggest", label: "Suggest changes for me to approve" },
  { value: "act_undoable", label: "Make changes I can undo" },
  { value: "autonomous", label: "It can freely change data" },
];

// the small tool buttons under the panel title (Search Google, Ask AI)
const toolButtonSx = {
  ...linkButtonSx,
  padding: "1px 10px",
  lineHeight: 1.6,
  color: colors.text,
  border: `1px solid ${colors.borderStrong}`,
  borderRadius: "6px",
  "&:hover": { border: `1px solid ${colors.blueText}`, backgroundColor: colors.blueTint },
  "& .MuiButton-startIcon": { marginRight: "4px", marginLeft: 0 },
};

const aiBoxStyle: React.CSSProperties = {
  marginTop: 8,
  padding: 10,
  border: `1px solid ${colors.border}`,
  borderRadius: 6,
  backgroundColor: colors.bg,
  fontSize: 12,
};

const aiQuestionStyle: React.CSSProperties = { display: "block", fontSize: 12, marginBottom: 4 };

// who can review a flag; none is picked until the person picks one
const reviewerChoices: { value: Reviewer; label: string }[] = [
  { value: "human", label: "Human" },
  { value: "ai", label: "AI" },
  { value: "either", label: "Either" },
];

// reviewer choices: gray outline until picked, then filled blue so the choice is unmistakable
const choiceSx = {
  ...linkButtonSx,
  padding: "1px 10px",
  lineHeight: 1.6,
  color: colors.text,
  border: `1px solid ${colors.borderStrong}`,
  borderRadius: "6px",
  "&:hover": { border: `1px solid ${colors.blueText}`, backgroundColor: colors.blueTint },
};

const pickedChoiceSx = {
  ...choiceSx,
  color: "#ffffff",
  border: `1px solid ${colors.blue}`,
  backgroundColor: colors.blue,
  "&:hover": { border: `1px solid ${colors.blue}`, backgroundColor: colors.blueHover },
};

// same shape as the flag buttons, in gray, for backing out of the flag form
const cancelButtonSx = {
  ...flagButtonSx,
  color: colors.textMuted,
  border: `1px solid ${colors.borderStrong}`,
  "&:hover": { border: `1px solid ${colors.textMuted}`, backgroundColor: "rgba(157, 167, 179, 0.1)" },
};

// export the component
export default CellPanel;
