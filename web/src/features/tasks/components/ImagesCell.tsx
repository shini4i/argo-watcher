import { useState, useCallback } from 'react';
import { Box, ButtonBase, Stack, Typography } from '@mui/material';
import type { Image } from '../../../data/types';
import { tokens } from '../../../theme/tokens';
import { EmptyCell } from './EmptyCell';

interface ImagesCellProps {
  readonly images?: readonly Image[];
}

/** Strips common ghcr.io/docker.io prefixes so the visible label fits the column. */
export const stripRegistryPrefix = (image: string): string => {
  const cleaned = image.replace(/^ghcr\.io\/[^/]+\//, '').replace(/^docker\.io\/(library\/)?/, '');
  const parts = cleaned.split('/');
  return parts.at(-1) || cleaned;
};

interface ImageRowProps {
  readonly image: Image;
}

/** Widest a tag badge may grow, in px, before its label is ellipsised. */
export const TAG_MAX_WIDTH = 120;

/**
 * The tag badge never wraps or shrinks — a hyphenated tag would otherwise break
 * after the hyphen and spill out of the fixed-height badge.
 */
const ImageRow = ({ image }: ImageRowProps) => (
  <Stack
    direction="row"
    spacing={0.75}
    sx={{
      alignItems: 'center',
      minWidth: 0
    }}>
    <Typography
      component="span"
      sx={{
        fontFamily: tokens.fontMono,
        fontSize: 12,
        color: 'text.primary',
        minWidth: 0,
        overflow: 'hidden',
        textOverflow: 'ellipsis',
        whiteSpace: 'nowrap',
      }}
      title={image.image}
    >
      {stripRegistryPrefix(image.image)}
    </Typography>
    <Box
      component="span"
      title={image.tag}
      sx={{
        // inline-block, not inline-flex: text-overflow is ignored on a flex
        // container, which clips the tag mid-character instead of ellipsizing.
        display: 'inline-block',
        flexShrink: 0,
        maxWidth: TAG_MAX_WIDTH,
        whiteSpace: 'nowrap',
        overflow: 'hidden',
        textOverflow: 'ellipsis',
        height: 20,
        lineHeight: '20px',
        padding: '0 6px',
        borderRadius: '4px',
        backgroundColor: theme =>
          theme.palette.mode === 'dark' ? tokens.surface2Dark : tokens.surface2,
        color: 'text.primary',
        fontFamily: tokens.fontMono,
        fontSize: 12,
        fontWeight: 500,
      }}
    >
      {image.tag}
    </Box>
  </Stack>
);

/** The "+N more" toggle reveals the remaining images in place. */
export const ImagesCell = ({ images }: ImagesCellProps) => {
  const [expanded, setExpanded] = useState(false);
  const handleToggle = useCallback(() => setExpanded(prev => !prev), []);

  if (!images?.length) {
    return <EmptyCell />;
  }

  const [primary, ...rest] = images;
  const moreCount = rest.length;

  return (
    <Stack spacing={0.5} sx={{ minWidth: 0 }}>
      <ImageRow image={primary} />
      {moreCount > 0 && !expanded && (
        <ButtonBase
          onClick={handleToggle}
          sx={{
            justifyContent: 'flex-start',
            fontFamily: tokens.fontMono,
            fontSize: 12,
            color: 'text.secondary',
            '&:hover': { color: 'text.primary' },
          }}
        >
          +{moreCount} more
        </ButtonBase>
      )}
      {expanded && (
        <>
          {rest.map((image, index) => (
            <ImageRow key={`${image.image}:${image.tag}:${index}`} image={image} />
          ))}
          <ButtonBase
            onClick={handleToggle}
            sx={{
              justifyContent: 'flex-start',
              fontFamily: tokens.fontMono,
              fontSize: 12,
              color: 'text.secondary',
              '&:hover': { color: 'text.primary' },
            }}
          >
            Show less
          </ButtonBase>
        </>
      )}
    </Stack>
  );
};
