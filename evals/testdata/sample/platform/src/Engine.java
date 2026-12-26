// SPDX-License-Identifier: Apache-2.0
package com.example.platform;

/** Runs a simulation. */
public final class Engine {
    private final EngineConfig config;

    public Engine(EngineConfig config) {
        this.config = config;
    }

    public int run(int steps) {
        return steps < 0 ? 0 : steps * config.seed();
    }
}
