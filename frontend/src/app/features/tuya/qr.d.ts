export default class QRCode {
  constructor(version: number, correction: number);
  addData(value: string): void;
  make(): void;
  getModuleCount(): number;
  isDark(row: number, column: number): boolean;
}
