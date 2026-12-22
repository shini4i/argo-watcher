import { isAccessDenied } from './httpError';
import { resolveWebSocketUrl, webSocketProtocols } from './webSocketUrl';
import { getBrowserWindow } from '../shared/utils';

/** Subscribed listener signature invoked whenever the tracked state changes. */
export type WsStatusListener<T> = (state: T) => void;

const WS_RETRY_DELAY_MS = 5000;

/**
 * Base class for a server-owned signal that the UI mirrors: the state is
 * bootstrapped over REST, then kept current from frames pushed on the shared
 * `/ws` socket, and broadcast to subscribers. It owns the socket lifecycle
 * (single connection while listeners exist, reconnect with a fixed delay,
 * teardown when the last listener leaves) and the ordering guards below.
 *
 * `T` must be non-nullable: `null` is reserved for "nothing cached yet".
 */
export abstract class WsStatusService<T extends NonNullable<unknown>> {
  private currentStatus: T | null = null;
  private readonly listeners = new Set<WsStatusListener<T>>();
  private socket: WebSocket | null = null;
  private reconnectHandle: number | null = null;
  private refetchHandle: number | null = null;
  // Ordering guards so an out-of-order async result can never revert the state
  // to a stale value. Both matter because a (re)connect can have a bootstrap and
  // an onopen fetch in flight at once, alongside live WS pushes and any
  // imperative action this client takes:
  //   fetchSeq        - only the most recently issued fetch may apply its result;
  //                     older concurrent fetches are dropped.
  //   stateGeneration - bumped on every authoritative update (a recognised WS
  //                     frame, or an imperative action); a fetch is dropped if
  //                     one landed while it was in flight, so a slow REST
  //                     response cannot clobber it.
  private fetchSeq = 0;
  private stateGeneration = 0;

  protected constructor(private readonly logPrefix: string) {}

  /** Reads the authoritative state from the backend. */
  protected abstract fetchState(): Promise<T>;

  /**
   * Maps a text frame to a new state, or `undefined` when the frame belongs to
   * another signal sharing the socket. Returning `undefined` — rather than an
   * unchanged state — is what keeps unrelated traffic from invalidating a
   * reconcile that is still in flight.
   */
  protected abstract parseMessage(payload: string): T | undefined;

  /**
   * Fetches the authoritative state and broadcasts it, but only if it is still
   * the newest fetch AND no authoritative update landed while it was in flight;
   * otherwise it is dropped and the winning state is returned instead, so
   * REST/WebSocket ordering races cannot revert subscribers to a stale value.
   */
  public async fetchStatus(): Promise<T> {
    const seq = ++this.fetchSeq;
    const generation = this.stateGeneration;
    const state = await this.fetchState();
    if (seq !== this.fetchSeq || generation !== this.stateGeneration) {
      return this.currentStatus ?? state;
    }
    this.updateStatus(state);
    return state;
  }

  public subscribe(listener: WsStatusListener<T>): () => void {
    this.listeners.add(listener);

    if (this.currentStatus === null) {
      this.syncStatus('Failed to fetch initial status');
    } else {
      listener(this.currentStatus);
    }

    this.ensureSocket();

    return () => {
      this.listeners.delete(listener);
      if (this.listeners.size > 0) {
        return;
      }
      this.teardownSocket();
    };
  }

  /**
   * Applies a state we know first-hand — a recognised WebSocket frame or an
   * action this client performed — and invalidates any REST fetch still in
   * flight, so a slower response carrying the pre-change value cannot overwrite it.
   */
  protected applyAuthoritative(state: T) {
    this.stateGeneration++;
    this.updateStatus(state);
  }

  /**
   * Fetches the state and tries again after a failure, because the socket reports only
   * transitions and would never correct a state missed here. A refused read is final.
   */
  private syncStatus(failureMessage: string) {
    this.fetchStatus().catch(error => {
      console.error(`[${this.logPrefix}] ${failureMessage}`, error);
      if (this.listeners.size === 0 || this.refetchHandle !== null || isAccessDenied(error)) {
        return;
      }
      this.refetchHandle =
        getBrowserWindow()?.setTimeout(() => {
          this.refetchHandle = null;
          this.syncStatus(failureMessage);
        }, WS_RETRY_DELAY_MS) ?? null;
    });
  }

  private updateStatus(state: T) {
    this.currentStatus = state;
    for (const listener of this.listeners) {
      listener(state);
    }
  }

  private ensureSocket() {
    if (this.socket || this.listeners.size === 0) {
      return;
    }

    const url = resolveWebSocketUrl();
    // Handlers close over this socket rather than reading `this.socket`, so a
    // retired connection can never act on behalf of its replacement.
    const socket = new WebSocket(url, webSocketProtocols());
    this.socket = socket;

    // Re-bootstrap against the authoritative state on every (re)connect: the
    // server only pushes on transitions, and with multiple replicas a transition
    // can come from another one. A change that happened while this socket was
    // down — or before a failed bootstrap fetch — would otherwise leave the
    // client showing a stale state.
    socket.onopen = () => {
      this.syncStatus('Failed to reconcile status on connect');
    };

    socket.onmessage = event => {
      const payload = typeof event.data === 'string' ? event.data : '';
      const next = this.parseMessage(payload);
      if (next !== undefined) {
        this.applyAuthoritative(next);
      }
    };

    socket.onclose = () => {
      // A closing socket reports back asynchronously, so this can arrive after a
      // teardown already replaced it (React remounts a subscriber often enough
      // for that to be routine). Acting on it would abandon the live replacement
      // and open a third connection.
      if (this.socket !== socket) {
        return;
      }
      this.socket = null;
      if (this.listeners.size > 0) {
        this.scheduleReconnect();
      }
    };

    socket.onerror = error => {
      console.error(`[${this.logPrefix}] WebSocket error`, error);
      socket.close();
    };
  }

  private scheduleReconnect() {
    if (this.reconnectHandle !== null) {
      return;
    }

    const browserWindow = getBrowserWindow();
    if (!browserWindow) {
      return;
    }

    this.reconnectHandle = browserWindow.setTimeout(() => {
      this.reconnectHandle = null;
      this.ensureSocket();
    }, WS_RETRY_DELAY_MS);
  }

  private teardownSocket() {
    if (this.reconnectHandle !== null) {
      const browserWindow = getBrowserWindow();
      browserWindow?.clearTimeout(this.reconnectHandle);
      this.reconnectHandle = null;
    }

    if (this.refetchHandle !== null) {
      getBrowserWindow()?.clearTimeout(this.refetchHandle);
      this.refetchHandle = null;
    }

    this.socket?.close();
    this.socket = null;
    // Forget the cached state so a later re-subscribe bootstraps a fresh fetch
    // instead of replaying a value that may have gone stale while nobody was
    // listening. Bumping fetchSeq invalidates any fetch issued before the
    // teardown, which would otherwise repopulate the cache as it resolves.
    this.fetchSeq++;
    this.currentStatus = null;
  }
}
