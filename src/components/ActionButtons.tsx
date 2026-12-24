import React, { useState } from 'react';
import { colors, monoFont } from "../config/theme";
import {
  Button,
  Tooltip,
  type SxProps,
  type Theme,
} from '@mui/material';

import HistoryIcon from '@mui/icons-material/History';
import PersonOutlineIcon from '@mui/icons-material/PersonOutline';
import SmartToyOutlinedIcon from '@mui/icons-material/SmartToyOutlined';
import SettingsOutlinedIcon from '@mui/icons-material/SettingsOutlined';
import TableViewIcon from '@mui/icons-material/TableView';
import AddBoxRoundedIcon from '@mui/icons-material/AddBoxRounded';
import IndeterminateCheckBoxRoundedIcon from
  '@mui/icons-material/IndeterminateCheckBoxRounded';

// custom style for primary brand button and action buttons
const primaryGridButtonSx: SxProps<Theme> = {
  backgroundColor: colors.blue,
  border: `1px solid ${colors.blue}`,
  boxShadow: 'none',
  textTransform: 'none',
  fontFamily: monoFont,
  color: '#fff',

  '&:hover': {
    backgroundColor: colors.blueHover,
    boxShadow: 'none',
  },
};

// the brand button: filled blue, the same size as the other bar buttons
const primaryGridButtonLargeSx: SxProps<Theme> = {
  ...primaryGridButtonSx,
  fontSize: '0.9em',
  fontWeight: 600,
  padding: '4px 10px',
  minHeight: 32,
};

// custom style for action buttons
// on the dark bar the actions are quiet, so the blue Drafty button stays the one thing that stands out
const gridActionButtonSx: SxProps<Theme> = {
  ...primaryGridButtonSx,
  backgroundColor: 'transparent',
  border: `1px solid ${colors.border}`,
  color: colors.text,

  '&:hover': {
    backgroundColor: colors.raised,
    borderColor: colors.borderStrong,
    boxShadow: 'none',
  },

  fontSize: '0.9em',
  padding: '4px 10px',
  minHeight: 32,

  '& .MuiButton-startIcon': {
    marginRight: '6px',
  },
};

// interface for action buttons props
interface ActionButtonsProps {
  backendAvailable?: boolean;
  flashDowntimeMessage?: boolean;
  showDowntimeMessage?: () => void;
  datasetLabel: string;
  handleDeleteRow?: () => void;
  setIsDeletingRow?: React.Dispatch<React.SetStateAction<boolean>>;
  setIsAddingRow?: React.Dispatch<React.SetStateAction<boolean>>;
  handleEditHistory: () => void;
  handleData: () => void;
  handleHomePage: () => void;
  // shows the key to the grid's provenance icons
  showProvenanceKey?: boolean;
  // adds the admin icon to the key, only when the grid shows one
  showAdminInKey?: boolean;
}

// component for action buttons - appear at top of grid page in header
const ActionButtons: React.FC<ActionButtonsProps> = ({
  backendAvailable,
  flashDowntimeMessage,
  showDowntimeMessage,
  datasetLabel,
  handleDeleteRow,
  setIsDeletingRow,
  setIsAddingRow,
  handleEditHistory,
  handleData,
  handleHomePage,
  showProvenanceKey,
  showAdminInKey,
}) => (
  <div style={{ padding: '0.5em', backgroundColor: colors.surface, borderBottom: `1px solid ${colors.border}` }}>
    <div style={{ display: 'flex', alignItems: 'center', gap: '0.5em' }}>

      {/* Primary brand button - goes back to home page */}
      <Button
        variant="contained"
        onClick={handleHomePage}
        sx={primaryGridButtonLargeSx}
      >
        Drafty
      </Button>

      {/* Data view - go to dataset page */}
      <Tooltip title={datasetLabel} arrow>
        <Button
          onClick={handleData}
          sx={gridActionButtonSx}
          startIcon={<TableViewIcon fontSize="small" />}
        >
          {datasetLabel}
        </Button>
      </Tooltip>

      {/* Edit history - go to edit history page */}
      <Tooltip title="Edit History" arrow>
        <Button
          onClick={handleEditHistory}
          sx={gridActionButtonSx}
          startIcon={<HistoryIcon fontSize="small" />}
        >
          Edit History
        </Button>
      </Tooltip>

      {/* Add row - pull up add row modal and handle it */}
      {setIsAddingRow && (
        <Tooltip title="Add Row" arrow>
          <Button
            onClick={() => {
              if (backendAvailable) {
                setIsAddingRow(true);
              } else {
                showDowntimeMessage?.();
              }
            }}
            sx={gridActionButtonSx}
            startIcon={<AddBoxRoundedIcon fontSize="small" />}
          >
            Add Row
          </Button>
        </Tooltip>
      )}

      {/* Delete row - pull up delete row modal and handle it */}
      {handleDeleteRow && setIsDeletingRow && (
        <Tooltip title="Delete Row" arrow>
          <Button
            onClick={() => {
              if (backendAvailable) {
                setIsDeletingRow(true);
                handleDeleteRow();
              } else {
                showDowntimeMessage?.();
              }
            }}
            sx={gridActionButtonSx}
            startIcon={
              <IndeterminateCheckBoxRoundedIcon fontSize="small" />
            }
          >
            Delete Row
          </Button>
        </Tooltip>
      )}

      {/* key to the grid's provenance icons: who made each marked value current. Unmarked cells hold
          values carried over from the earlier Drafty */}
      {showProvenanceKey && (
        <div aria-label="Key to the grid's icons" style={keyStyle}>
          <span>Edits by</span>
          <span style={keyItemStyle}>
            <PersonOutlineIcon sx={keyIconSx} aria-hidden="true" /> Person
          </span>
          <span style={keyItemStyle}>
            <SmartToyOutlinedIcon sx={keyIconSx} aria-hidden="true" /> AI
          </span>
          {showAdminInKey && (
            <span style={keyItemStyle}>
              <SettingsOutlinedIcon sx={keyIconSx} aria-hidden="true" /> Admin
            </span>
          )}
        </div>
      )}

      {/* Downtime message if backend is not available */}
      {!backendAvailable && (
        <div
          style={{
            marginLeft: 'auto',
            maxWidth: '500px',
            color: colors.text,
            border: `1px solid ${colors.borderStrong}`,
            borderRadius: '5px',
            padding: '4px 10px',
            fontFamily: monoFont,
            fontSize: '0.80em',
            lineHeight: 1.2,
            textAlign: 'center',
            transform: flashDowntimeMessage ? 'scale(1.04)' : 'scale(1)',
            backgroundColor: flashDowntimeMessage
              ? 'rgba(255,255,255,0.18)'
              : 'transparent',
            transition: 'all 0.2s ease',
          }}
        >
          We're sorry the database is under repair or down. All edits are paused.
        </div>
      )}
    </div>
  </div>
);

// the key sits at the right of the bar, in the grid icons' muted color
const keyStyle: React.CSSProperties = {
  marginLeft: 'auto',
  display: 'flex',
  alignItems: 'center',
  gap: '14px',
  padding: '0 6px',
  color: colors.textMuted,
  fontFamily: monoFont,
  fontSize: '0.8em',
  whiteSpace: 'nowrap',
};

const keyItemStyle: React.CSSProperties = { display: 'inline-flex', alignItems: 'center', gap: '4px' };

const keyIconSx = { fontSize: 15, color: colors.textMuted };

// export the component
export default ActionButtons;