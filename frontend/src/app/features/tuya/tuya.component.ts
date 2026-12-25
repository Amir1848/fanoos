import { Component, inject, OnDestroy } from '@angular/core';
import { HttpClient, HttpErrorResponse } from '@angular/common/http';
import { exhaustMap, filter, map, Subscription, switchMap, take, timeout, timer, TimeoutError } from 'rxjs';
import QRCode from './qr';

interface Device {
  id: string;
  name: string;
  home: string;
  product_name: string;
  product_id: string;
  category: string;
  online: boolean;
  local_key: string;
}

@Component({
  standalone: true,
  templateUrl: './tuya.component.html',
  styles: [`
    .card { padding: 22px; }
    form, .scan { max-width: 520px; margin: 4vh auto; }
    p { color: var(--text-secondary); line-height: 1.9; }
    input { width: 100%; margin: 8px 0 16px; }
    .scan { text-align: center; }
    img { width: min(100%, 260px); image-rendering: pixelated; }
    .grid { display: grid; gap: 16px; grid-template-columns: repeat(auto-fit,minmax(min(100%,340px),1fr)); }
    .row { display:flex; align-items:center; justify-content:space-between; gap:8px; flex-wrap:wrap; }
    article { overflow-wrap:anywhere; }
    code { user-select: all; }
    .key { border-top: 1px solid var(--border); padding-top: 12px; margin-top: 16px; }
    .online { color: #15845a; }
    [role=alert] { color: #c34242; }
  `],
})
export class TuyaComponent implements OnDestroy {
  private http = inject(HttpClient);
  private request?: Subscription;
  busy = false;
  qr = '';
  error = '';
  devices?: Device[];
  visible?: Device;

  start(code: string) {
    if (!code || this.busy) return;
    this.busy = true;
    this.error = '';
    this.request = this.http.post<{ token: string }>('/api/tuya/login', { code }).pipe(
      switchMap(({ token }) => {
        this.qr = renderQR('smartlife--qrLogin?token=' + token);
        return timer(2000, 2000).pipe(
          exhaustMap(() => this.http.post<{ devices?: Device[] }>('/api/tuya/devices', { code, token })),
          map(result => result.devices),
          filter((rows): rows is Device[] => !!rows),
          take(1),
          timeout(150000),
        );
      }),
    ).subscribe({
      next: rows => {
        this.reset();
        this.devices = rows;
      },
      error: (e: HttpErrorResponse | TimeoutError) => {
        this.reset();
        this.error = e instanceof TimeoutError ? 'زمان تأیید تمام شد. کد جدید بگیرید.'
          : e.status === 403 ? 'دسترسی مدیریت محیط‌ها لازم است.'
          : e.status === 422 || e.status === 400 ? 'کد کاربری را بررسی کنید.'
          : 'دریافت اطلاعات از تویا ممکن نشد. دوباره تلاش کنید.';
      },
    });
  }

  reset() {
    this.request?.unsubscribe();
    this.request = undefined;
    this.devices = this.visible = undefined;
    this.busy = false;
    this.qr = '';
  }

  ngOnDestroy() { this.reset(); }
}

// Render locally so no third-party QR service receives the login token.
function renderQR(value: string): string {
  const qr = new QRCode(0, 0); // automatic version, medium error correction
  qr.addData(value);
  qr.make();
  const size = qr.getModuleCount();
  const canvas = document.createElement('canvas');
  canvas.width = canvas.height = (size + 8) * 6;
  const ctx = canvas.getContext('2d')!;
  ctx.fillStyle = 'white';
  ctx.fillRect(0, 0, canvas.width, canvas.height);
  ctx.fillStyle = 'black';
  for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; x++) {
      if (qr.isDark(y, x)) ctx.fillRect((x + 4) * 6, (y + 4) * 6, 6, 6);
    }
  }
  return canvas.toDataURL();
}
