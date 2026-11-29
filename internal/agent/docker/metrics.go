// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package docker

import "github.com/prometheus/client_golang/prometheus"

// The series of the docker collector (spec 081, FR-010). Every container series carries the label
// container (its name, see identity) and the host the server forces; no id, state or exit code is
// ever a label, since each would make new series at every restart. The image is a label of the
// info series only.
var (
	upDesc = prometheus.NewDesc("epiak_docker_up",
		"Whether the container engine answered this round (1); absent on a host with no engine socket.", nil, nil)
	engineUpDesc = prometheus.NewDesc("epiak_container_engine_up",
		"Whether an engine socket answered this round (1), on a host with more than one engine socket; the engine read is the first that answers and has containers.",
		[]string{"engine"}, nil)
	containersDesc = prometheus.NewDesc("epiak_docker_containers",
		"Containers the engine lists, every state.", nil, nil)
	omittedDesc = prometheus.NewDesc("epiak_docker_containers_omitted",
		"Containers past the per-host cap, with no series and not in the list.", nil, nil)

	infoDesc = prometheus.NewDesc("epiak_container_info", "A container (1), with its image and Compose project and service.",
		[]string{"container", "image", "compose_project", "compose_service"}, nil)
	runningDesc = prometheus.NewDesc("epiak_container_running", "Whether the container runs (1); paused is 0.",
		[]string{"container"}, nil)
	healthyDesc = prometheus.NewDesc("epiak_container_healthy",
		"The healthcheck's verdict, 1 healthy, 0 unhealthy; absent without a healthcheck or while it starts.",
		[]string{"container"}, nil)
	exitsDesc = prometheus.NewDesc("epiak_container_exits_total",
		"Exits no stop or kill asked for, counted by the agent from its start.", []string{"container"}, nil)
	lastExitDesc = prometheus.NewDesc("epiak_container_last_exit_code",
		"The exit code of a container that is not running.", []string{"container"}, nil)
	exitRequestedDesc = prometheus.NewDesc("epiak_container_exit_requested",
		"Whether the last exit of a container that is not running was asked for (1) or not (0); absent when unknown.",
		[]string{"container"}, nil)
	oomDesc = prometheus.NewDesc("epiak_container_oom_kills_total",
		"Processes of the container the kernel killed for memory, counted by the agent from its start.", []string{"container"}, nil)
	startedDesc = prometheus.NewDesc("epiak_container_started_timestamp_seconds",
		"When a running container started.", []string{"container"}, nil)
	imageChangedDesc = prometheus.NewDesc("epiak_container_image_changed_timestamp_seconds",
		"When the image behind the container's name last changed.", []string{"container"}, nil)
	cpuDesc = prometheus.NewDesc("epiak_container_cpu_seconds_total", "CPU time of a running container, by mode.",
		[]string{"container", "mode"}, nil)
	cpuLimitDesc = prometheus.NewDesc("epiak_container_cpu_limit_cpus",
		"The CPU limit of a running container, in CPUs; absent without one.", []string{"container"}, nil)
	workingSetDesc = prometheus.NewDesc("epiak_container_memory_working_set_bytes",
		"Memory of a running container, its inactive file cache left out.", []string{"container"}, nil)
	memLimitDesc = prometheus.NewDesc("epiak_container_memory_limit_bytes",
		"The memory limit of a running container; absent without one.", []string{"container"}, nil)
	swapDesc = prometheus.NewDesc("epiak_container_swap_bytes", "Swap a running container uses.", []string{"container"}, nil)
	pidsDesc = prometheus.NewDesc("epiak_container_pids", "Processes and threads in a running container.",
		[]string{"container"}, nil)
	rxDesc = prometheus.NewDesc("epiak_container_network_receive_bytes_total",
		"Bytes a running container received, every interface but lo; absent on the host's network.", []string{"container"}, nil)
	txDesc = prometheus.NewDesc("epiak_container_network_transmit_bytes_total",
		"Bytes a running container sent, every interface but lo; absent on the host's network.", []string{"container"}, nil)
)
