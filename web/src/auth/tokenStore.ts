let accessToken: string | null = null;
let tokenVersion = 0;

export const setAccessToken = (token: string | null) => {
  if (token !== accessToken) {
    tokenVersion += 1;
  }
  accessToken = token;
};

export const getAccessToken = () => accessToken;

/** Names the current token without revealing it: the number changes when the token does. */
export const getTokenVersion = () => tokenVersion;

/** Ends the session locally only: the token is not revoked at the provider. */
export const clearAccessToken = () => {
  setAccessToken(null);
};
