import { Button, IconButton, Link } from '@mui/material';
import { styled } from '@mui/material/styles';
import { createLink } from '@tanstack/react-router';

// Material UI components that navigate in the app. `to`, `params` and `search`
// are checked against the routes.

export const ButtonLink = createLink(Button);
export const IconButtonLink = createLink(IconButton);
export const TextLink = createLink(Link);
/** A bare anchor, for a card or row that is one link as a whole. Takes `sx`. */
export const BlockLink = createLink(styled('a')());
