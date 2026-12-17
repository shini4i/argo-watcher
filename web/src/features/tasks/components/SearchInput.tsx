import { useEffect, useRef, useState, type RefObject } from 'react';
import { Box, IconButton, InputAdornment, TextField, useMediaQuery } from '@mui/material';
import { useTheme } from '@mui/material/styles';
import SearchIcon from '@mui/icons-material/Search';
import { tokens } from '../../../theme/tokens';
import { usePauseRefresh } from './TaskListContext';

/** Mirrors the API's own cap; a longer term is rejected with HTTP 400. */
const MAX_QUERY_LENGTH = 255;

// Measured in code points, as the API counts runes: the DOM `maxLength` measures
// UTF-16 code units, stopping an emoji term at half the length the API accepts.
// Surrounding whitespace is measured out but left in the draft, since the term
// is trimmed before it is sent and stripping it here would stop a typed space.
const clampQuery = (value: string): string => {
  const trimmed = value.trim();
  const points = [...trimmed];
  return points.length > MAX_QUERY_LENGTH ? points.slice(0, MAX_QUERY_LENGTH).join('') : value;
};

interface SearchInputProps {
  readonly value: string;
  readonly onChange: (next: string) => void;
  readonly placeholder?: string;
  readonly debounceMs?: number;
  /** Lets the page's "/" shortcut focus this field without reaching into the DOM. */
  readonly focusRef?: RefObject<(() => void) | null>;
}

/**
 * @description Reports the committed query to `onChange`, debounced, since each
 * commit reaches the backend as a filtered task query. Auto-refresh stays paused
 * while focused (and briefly after blur) so the list does not reshuffle
 * mid-keystroke. Below 1200 px the input collapses into an icon button when it
 * has no value, to keep the toolbar from squeezing the other controls.
 */
export const SearchInput = ({
  value,
  onChange,
  placeholder = 'Search…',
  debounceMs = 350,
  focusRef,
}: SearchInputProps) => {
  const theme = useTheme();
  const isWide = useMediaQuery('(min-width: 1200px)');
  const [draft, setDraft] = useState(value);
  const [focused, setFocused] = useState(false);
  const [graceActive, setGraceActive] = useState(false);
  const [expanded, setExpanded] = useState(() => isWide || Boolean(value));
  const inputRef = useRef<HTMLInputElement | null>(null);

  // A query changed from outside replaces the draft; our own commit coming back
  // trimmed does not, or a pause between words would eat the typed space.
  // Adjusting during render is React's alternative to a sync-from-prop effect.
  const [committed, setCommitted] = useState(value);
  const [lastValue, setLastValue] = useState(value);
  if (lastValue !== value) {
    setLastValue(value);
    if (value.trim() !== committed.trim()) {
      setCommitted(value);
      setDraft(value);
    }
  }

  useEffect(() => {
    if (draft.trim() === value.trim()) {
      return undefined;
    }
    const handle = globalThis.setTimeout(() => {
      setCommitted(draft);
      onChange(draft);
    }, debounceMs);
    return () => globalThis.clearTimeout(handle);
  }, [draft, debounceMs, onChange, value]);

  // Blur starts the grace period, so the release trails the last debounced
  // onChange rather than racing a fresh refetch.
  useEffect(() => {
    if (focused || !graceActive) {
      return undefined;
    }
    const handle = globalThis.setTimeout(() => setGraceActive(false), debounceMs + 100);
    return () => globalThis.clearTimeout(handle);
  }, [focused, graceActive, debounceMs]);

  // A non-empty value forces expansion so the query stays visible — collapsing
  // it would hide the user's own input. While the user is typing `expanded` is
  // left alone; otherwise backspacing the last char (value → '') would collapse
  // the input mid-keystroke on narrow viewports.
  const [lastGate, setLastGate] = useState({ isWide, value, focused });
  if (lastGate.isWide !== isWide || lastGate.value !== value || lastGate.focused !== focused) {
    setLastGate({ isWide, value, focused });
    if (!focused) {
      setExpanded(isWide || Boolean(value));
    }
  }

  usePauseRefresh('search', focused || graceActive);

  // Expanding first, then focusing on the next frame, covers the collapsed
  // narrow-viewport state where the input is not mounted yet.
  useEffect(() => {
    if (!focusRef) {
      return undefined;
    }
    focusRef.current = () => {
      setExpanded(true);
      requestAnimationFrame(() => inputRef.current?.focus());
    };
    return () => {
      focusRef.current = null;
    };
  }, [focusRef]);

  if (!expanded) {
    return (
      <IconButton
        aria-label="Open search"
        onClick={() => {
          setExpanded(true);
          // Focus after the TextField mounts.
          requestAnimationFrame(() => inputRef.current?.focus());
        }}
        sx={{
          width: 36,
          height: 34,
          borderRadius: `${tokens.radiusMd}px`,
          border: `1px solid ${theme.palette.divider}`,
          backgroundColor: theme.palette.background.paper,
          color: theme.palette.text.secondary,
          '&:hover': { borderColor: theme.palette.text.secondary },
        }}
      >
        <SearchIcon fontSize="small" />
      </IconButton>
    );
  }

  return (
    <TextField
      size="small"
      value={draft}
      onChange={event => setDraft(clampQuery(event.target.value))}
      placeholder={placeholder}
      inputRef={inputRef}
      slotProps={{
        htmlInput: {
          'aria-label': 'Search tasks',
          onFocus: () => setFocused(true),
          onBlur: () => {
            setFocused(false);
            setGraceActive(true);
            if (!isWide && !draft) {
              setExpanded(false);
            }
          },
        },
        input: {
          startAdornment: (
            <InputAdornment position="start">
              <SearchIcon fontSize="small" sx={{ color: theme.palette.text.secondary }} />
            </InputAdornment>
          ),
          endAdornment:
            focused || draft ? null : (
              <InputAdornment position="end">
                <Box
                  aria-hidden
                  component="kbd"
                  sx={{
                    fontFamily: tokens.fontMono,
                    fontSize: 11,
                    padding: '1px 5px',
                    borderRadius: '4px',
                    color: theme.palette.text.secondary,
                    backgroundColor:
                      theme.palette.mode === 'dark' ? 'rgba(255,255,255,0.08)' : 'rgba(0,0,0,0.05)',
                  }}
                >
                  /
                </Box>
              </InputAdornment>
            ),
          sx: { height: 34, borderRadius: `${tokens.radiusMd}px`, fontSize: 13.5 },
        },
      }}
      sx={{ minWidth: 220 }}
    />
  );
};
