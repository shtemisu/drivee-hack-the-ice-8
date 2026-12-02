export type Order = {
  id: string;
  name: string;
  rating: string;
  from: string;
  to: string;
  pickupKm: string;
  price: number;
  suggest: number;
  distance: string;
  best?: boolean;
};

export type AssistantAction = "idle" | "sent" | "skipped";
