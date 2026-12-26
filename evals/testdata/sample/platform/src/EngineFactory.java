// SPDX-License-Identifier: Apache-2.0
package com.example.platform;

import java.util.List;

public final class EngineFactory {
    public Engine make(EngineConfig config) {
        return new Engine(config);
    }

    public List<Engine> makeAll(List<EngineConfig> configs) {
        return configs.stream().map(Engine::new).toList();
    }
}
