import { Box } from '@mui/material';
import { keyframes, useTheme } from '@mui/material/styles';
import { tokens } from '../../theme/tokens';

const pulse = keyframes`
  0%, 100% { opacity: 1; }
  50% { opacity: 0.35; }
`;

interface StatusLampProps {
  /** Omit it for an unlit lamp, which reports nothing. */
  readonly color?: string;
  /** Pulses the lamp. Reserve it for something that is in progress right now. */
  readonly live?: boolean;
}

/**
 * @description The square lamp that marks a status everywhere in the interface.
 * It is hidden from assistive technology, so always pair it with the status in words.
 */
export const StatusLamp = ({ color, live = false }: StatusLampProps) => {
  const theme = useTheme();
  const unlit = theme.palette.mode === 'dark' ? tokens.lampUnlitDark : tokens.lampUnlit;

  return (
    <Box
      component="span"
      aria-hidden
      data-testid="status-lamp"
      sx={{
        display: 'inline-block',
        width: 8,
        height: 8,
        borderRadius: '2px',
        flexShrink: 0,
        backgroundColor: color ?? unlit,
        ...(live && {
          animation: `${pulse} 1.6s ease-in-out infinite`,
          '@media (prefers-reduced-motion: reduce)': { animation: 'none' },
        }),
      }}
    />
  );
};
