// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// The ports whose usual service a traffic suggestion names (#409). It is what usually runs on the
// port, never a certainty: the text says "usually". Each one has "port.<n>.name" and
// "port.<n>.what" in the catalogs; a port missing here is said to be one Epiak does not know.
export const knownPorts: readonly number[] = [
  22, 25, 53, 80, 111, 139, 389, 443, 445, 465, 587, 636, 1883, 2049, 2375, 2376, 3000, 3128, 3306, 5432, 5672, 6379, 6443,
  8006, 8007, 8080, 8086, 8123, 8443, 9090, 9100, 9200, 11434, 27017,
];

// usualPort is the first of ports (busiest first) whose service is known, or undefined.
export function usualPort(ports: readonly number[]): number | undefined {
  return ports.find((p) => knownPorts.includes(p));
}
