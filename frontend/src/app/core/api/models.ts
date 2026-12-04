export interface UserListItem {
  id: number;
  firstName: string;
  lastName: string;
  userName: string;
  phoneNumber: string;
  email: string;
  isAdmin: boolean;
}

export interface UserSave {
  id: number;
  userName: string;
  firstName: string;
  lastName: string;
  email: string;
  phoneNumber: string;
  password: string;
  isAdmin: boolean;
}

export interface RoleListItem {
  id: number;
  title: string;
  code: string;
}

export interface RoleSave {
  id: number;
  title: string;
  code: string;
}

export interface ResourceItem {
  id: number;
  resourceKey: string;
}

export interface EnvironmentListItem {
  id: number;
  name: string;
  description: string;
}

export interface EnvironmentSave {
  id: number;
  name: string;
  description: string;
}

export interface DeviceListItem {
  id: number;
  environmentId: number;
  deviceType: number;
  name: string;
  /** Provisioning identity of a controller board (WiFi MAC) — null for other device types. */
  chipId: string | null;
  positionX: number;
  positionY: number;
  rotation: number;
}

export interface DeviceSave {
  id: number;
  environmentId: number;
  deviceType: number;
  name: string;
  /** Empty string clears it; only controllers may set one. */
  chipId: string | null;
  positionX: number;
  positionY: number;
  rotation: number;
}

export interface LightState {
  on: boolean;
  online: boolean;
  ts: number;
  known: boolean;
}

export interface ControllerState {
  online: boolean;
  ts: number;
  known: boolean;
}

export interface DeviceLinkListItem {
  id: number;
  sourceDeviceId: number;
  targetDeviceId: number;
  linkType: number;
}

export interface DeviceLinkSave {
  sourceDeviceId: number;
  targetDeviceId: number;
  linkType: number;
}

/** The generic controller sketch + README, served by the public GET /api/firmware/source. */
export interface ControllerFirmwareSource {
  ino: string;
  readme: string;
}

/** Pin table for one controller board, served by GET /api/devices/:id/wiring. */
export interface WiringCircuit {
  linkId: number;
  index: number;
  guid: string;
  name: string;
  outputPin: number;
  buttonPin: number;
  activeHigh: boolean;
}

export interface ControllerWiring {
  deviceId: number;
  name: string;
  controllerButtonPin: number;
  circuits: WiringCircuit[];
  allowedPins: number[];
}

export interface ControllerWiringUpdate {
  controllerButtonPin: number;
  circuits: Pick<WiringCircuit, 'linkId' | 'outputPin' | 'buttonPin'>[];
}

export type ChatRole = 'user' | 'assistant' | 'system';

/** A tool the assistant executed (e.g. a light was turned on), rendered inline. */
export interface ChatAction {
  tool: string;
  deviceId?: number;
  deviceName?: string;
  text: string;
  ok: boolean;
}

export interface ChatMessage {
  role: ChatRole;
  content: string;
  actions?: ChatAction[];
}
