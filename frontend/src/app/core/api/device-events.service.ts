import { HttpClient, HttpErrorResponse } from '@angular/common/http';
import { DestroyRef, Injectable, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { EMPTY, Subscription, catchError, exhaustMap, timer } from 'rxjs';
import { AuthService } from '../auth/auth.service';
import { ToastService } from '../../shared/toast/toast.service';
import { DevicesService } from './devices.service';
import { LightState } from './models';

interface DeviceState extends LightState {
  environmentId: number;
  deviceId: number;
  deviceType: number;
}

// Scoped to the active screen. All its devices share one same-origin stream.
@Injectable()
export class DeviceEvents {
  private readonly http = inject(HttpClient);
  private readonly auth = inject(AuthService);
  private readonly devices = inject(DevicesService);
  private readonly toast = inject(ToastService);
  private readonly destroy = inject(DestroyRef);
  private source?: EventSource;
  private retry?: ReturnType<typeof setTimeout>;
  private watchdog?: ReturnType<typeof setTimeout>;
  private fallback?: Subscription;
  private env = 0;
  private retryMs = 1000;
  readonly states = signal(new Map<number, DeviceState>());
  readonly pending = signal(new Map<number, { on: boolean; timeout: ReturnType<typeof setTimeout> }>());
  readonly loading = signal(true);
  readonly disconnected = signal(false);

  constructor() {
    const visibility = () => {
      if (document.hidden) this.stop();
      else if (this.env) this.open();
    };
    document.addEventListener('visibilitychange', visibility);
    this.destroy.onDestroy(() => {
      document.removeEventListener('visibilitychange', visibility);
      this.stop();
      this.clearPending();
    });
  }

  connect(environmentId: number): void {
    this.stop();
    this.clearPending();
    this.env = environmentId;
    this.retryMs = 1000;
    this.states.set(new Map());
    this.loading.set(!!environmentId);
    this.disconnected.set(false);
    if (environmentId && !document.hidden) this.open();
  }

  private stop(): void {
    this.source?.close();
    this.source = undefined;
    clearTimeout(this.retry);
    clearTimeout(this.watchdog);
    this.fallback?.unsubscribe();
    this.fallback = undefined;
  }

  private open(): void {
    if (!this.auth.isAuthenticated || !this.env || document.hidden) return;
    if (typeof EventSource === 'undefined') {
      this.startFallback();
      return;
    }
    const source = new EventSource(`/api/devices/events?environmentId=${this.env}`);
    this.source = source;
    const failed = () => {
      if (source !== this.source) return;
      source.close();
      this.source = undefined;
      clearTimeout(this.watchdog);
      this.startFallback();
      this.retry = setTimeout(() => this.open(), this.retryMs);
      this.retryMs = Math.min(30000, this.retryMs * 2);
    };
    const arm = (ms: number) => {
      clearTimeout(this.watchdog);
      this.watchdog = setTimeout(failed, ms);
    };
    arm(8000);
    source.onerror = failed;
    source.addEventListener('reauth', failed);
    source.addEventListener('ping', () => {
      if (source === this.source) arm(65000);
    });
    source.addEventListener('snapshot', event => {
      if (source !== this.source) return;
      arm(65000);
      this.retryMs = 1000;
      this.fallback?.unsubscribe();
      this.fallback = undefined;
      this.apply(JSON.parse(event.data), true);
    });
    source.addEventListener('state', event => {
      if (source !== this.source) return;
      arm(65000);
      this.apply([JSON.parse(event.data)], false);
    });
  }

  // HttpClient also handles a 401 through the session interceptor. A new
  // snapshot cancels this subscription, including any in-flight response.
  private startFallback(): void {
    if (this.fallback) return;
    this.disconnected.set(true);
    this.fallback = timer(1000, 5000).pipe(
      exhaustMap(() => this.http.get<DeviceState[]>('/api/devices/states', {
        params: { environmentId: this.env }, timeout: 5000,
      }).pipe(catchError((err: HttpErrorResponse) => {
        this.loading.set(false);
        this.disconnected.set(true);
        if ([401, 403, 404].includes(err.status)) {
          this.stop();
          this.env = 0;
          this.states.set(new Map());
        }
        return EMPTY;
      }))),
    ).subscribe(rows => this.apply(rows, true));
  }

  private apply(rows: DeviceState[], snapshot: boolean): void {
    const next = snapshot ? new Map<number, DeviceState>() : new Map(this.states());
    for (const row of rows) {
      if (row.environmentId !== this.env) continue;
      next.set(row.deviceId, row);
      const pending = this.pending().get(row.deviceId);
      if (pending && (!row.online || row.on === pending.on)) this.finish(row.deviceId);
    }
    this.states.set(next);
    this.loading.set(false);
    this.disconnected.set(false);
  }

  // HTTP acknowledges dispatch only. The displayed switch always tracks
  // confirmed state, even if a physical toggle races the HTTP response.
  command(id: number, on: boolean): void {
    if (this.pending().has(id)) return;
    const current = this.states().get(id);
    const entry = {
      on,
      timeout: setTimeout(() => {
        this.finish(id);
        this.toast.error('تأیید وضعیت رله دریافت نشد');
      }, 8000),
    };
    this.pending.update(items => new Map(items).set(id, entry));
    this.devices.sendLightCommand(id, on).pipe(takeUntilDestroyed(this.destroy)).subscribe({
      next: () => {
        // An idempotent command may produce no new MQTT report.
        if (this.pending().get(id) === entry && current?.online && current.on === on) this.finish(id);
      },
      error: () => {
        if (this.pending().get(id) !== entry) return;
        this.finish(id);
        this.toast.error('خطا در ارسال دستور به رله MK601');
      },
    });
  }

  private finish(id: number): void {
    clearTimeout(this.pending().get(id)?.timeout);
    this.pending.update(items => {
      const next = new Map(items);
      next.delete(id);
      return next;
    });
  }

  private clearPending(): void {
    for (const item of this.pending().values()) clearTimeout(item.timeout);
    this.pending.set(new Map());
  }
}
