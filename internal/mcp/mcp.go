// Copyright (c) 2025 Neomantra BV

package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/ConAcademy/buttplug-mcp/internal/bp"
	"github.com/diamondburned/go-buttplug"
	"github.com/diamondburned/go-buttplug/device"
	"github.com/mark3labs/mcp-go/mcp"
	mcp_server "github.com/mark3labs/mcp-go/server"
)

const (
	regex10  = `^(0(\.\d+)?|1(\.0+)?)$`
	regexInt = `^[0-9]*$`
)

// Config is configuration for our MCP server
type Config struct {
	Name    string // Service Name
	Version string // Service Version

	UseSSE      bool   // Use SSE Transport instead of STDIO
	SSEHostPort string // HostPort to use for SSE
}

// we resort to module-global variable rather than setting up closures
var bpManager *bp.Manager

//////////////////////////////////////////////////////////////////////////////

func RunRouter(config Config, bpm *bp.Manager, logger *slog.Logger) error {
	// Set module global for handlers
	bpManager = bpm

	// Create the MCP Server
	mcpServer := mcp_server.NewMCPServer(config.Name, config.Version)
	registerTools(mcpServer)

	if config.UseSSE {
		sseServer := mcp_server.NewSSEServer(mcpServer)
		logger.Info("MCP SSE server started", "hostPort", config.SSEHostPort)
		if err := sseServer.Start(config.SSEHostPort); err != nil {
			return fmt.Errorf("MCP SSE server error: %w", err)
		}
	} else {
		logger.Info("MCP STDIO server started")
		if err := mcp_server.ServeStdio(mcpServer); err != nil {
			return fmt.Errorf("MCP STDIO server error: %w", err)
		}
	}

	return nil
}

///////////////////////////////////////////////////////////////////////////////

// registerTools registers tools+metadata with the passed MCPServer
func registerTools(mcpServer *mcp_server.MCPServer) error {
	// /devices
	mcpServer.AddResource(mcp.NewResource("/devices", "Device List",
		mcp.WithResourceDescription("List of connected Buttplug devices in JSON"),
		mcp.WithMIMEType("application/json"),
	), getDeviceListHandler)
	// /device/{id}
	mcpServer.AddResourceTemplate(mcp.NewResourceTemplate("/device/{id}", "Device Info by ID",
		mcp.WithTemplateDescription("Device information by device ID where `id` is a number from `/devices`"),
		mcp.WithTemplateMIMEType("application/json"),
	), getDeviceInfoHandler)
	// /device/{id}/rssi
	mcpServer.AddResourceTemplate(mcp.NewResourceTemplate("/device/{id}/rssi", "Signal Level for Device by ID",
		mcp.WithTemplateDescription("RSSI signal level by device ID where `id` is a number from `/devices`"),
		mcp.WithTemplateMIMEType("application/json"),
	), getDeviceRssiHandler)
	// /device/{id}/battery
	mcpServer.AddResourceTemplate(mcp.NewResourceTemplate("/device/{id}/battery", "Battery Level for Device by ID",
		mcp.WithTemplateDescription("Battery level by device ID where `id` is a number from `/devices`"),
		mcp.WithTemplateMIMEType("application/json"),
	), getDeviceBatteryHandler)
	// /device/vibrate
	mcpServer.AddTool(mcp.NewTool("device_vibrate",
		mcp.WithDescription("Vibrates device by `id`, selecting `strength` and optional `motor`"),
		mcp.WithNumber("id",
			mcp.Required(),
			mcp.Description("Device ID to query, sourced from `/devices`"),
			mcp.Pattern(regexInt),
		),
		mcp.WithNumber("strength",
			mcp.Required(),
			mcp.Description("Strength from 0.0 to 1.0, with 0.0 being off and 1.0 being full"),
			mcp.Pattern(regex10),
		),
		mcp.WithNumber("motor",
			mcp.Description("Motor number to vibrate, defaults to 0"),
			mcp.Pattern(regexInt),
		),
	), vibrateDeviceHandler)

	// device_capabilities - Query all actuators and sensors for a device
	mcpServer.AddTool(mcp.NewTool("device_capabilities",
		mcp.WithDescription("Returns all actuators and sensors supported by device: vibrators, linear actuators, rotators, and their step counts"),
		mcp.WithNumber("id",
			mcp.Required(),
			mcp.Description("Device ID to query, sourced from `/devices`"),
			mcp.Pattern(regexInt),
		),
	), deviceCapabilitiesHandler)

	// device_linear - Control linear actuators (air pump/contraction)
	mcpServer.AddTool(mcp.NewTool("device_linear",
		mcp.WithDescription("Controls linear actuator (air pump/contraction) on device. Moves to target position over specified duration."),
		mcp.WithNumber("id",
			mcp.Required(),
			mcp.Description("Device ID to control, sourced from `/devices`"),
			mcp.Pattern(regexInt),
		),
		mcp.WithNumber("position",
			mcp.Required(),
			mcp.Description("Target position from 0.0 (contracted) to 1.0 (extended)"),
			mcp.Pattern(regex10),
		),
		mcp.WithNumber("duration_ms",
			mcp.Required(),
			mcp.Description("Movement duration in milliseconds"),
			mcp.Pattern(regexInt),
		),
		mcp.WithNumber("actuator",
			mcp.Description("Linear actuator number, defaults to 0"),
			mcp.Pattern(regexInt),
		),
	), linearDeviceHandler)

	// device_rotate - Control rotators
	mcpServer.AddTool(mcp.NewTool("device_rotate",
		mcp.WithDescription("Controls rotation on devices that support it. Sets rotation speed and direction."),
		mcp.WithNumber("id",
			mcp.Required(),
			mcp.Description("Device ID to control, sourced from `/devices`"),
			mcp.Pattern(regexInt),
		),
		mcp.WithNumber("speed",
			mcp.Required(),
			mcp.Description("Rotation speed from 0.0 (stopped) to 1.0 (maximum)"),
			mcp.Pattern(regex10),
		),
		mcp.WithBoolean("clockwise",
			mcp.Description("Rotation direction: true for clockwise, false for counter-clockwise. Defaults to true."),
		),
		mcp.WithNumber("rotator",
			mcp.Description("Rotator number, defaults to 0"),
			mcp.Pattern(regexInt),
		),
	), rotateDeviceHandler)

	// device_stop - Stop all device actions
	mcpServer.AddTool(mcp.NewTool("device_stop",
		mcp.WithDescription("Immediately stops all actions on the device (vibration, rotation, linear movement)"),
		mcp.WithNumber("id",
			mcp.Required(),
			mcp.Description("Device ID to stop, sourced from `/devices`"),
			mcp.Pattern(regexInt),
		),
	), stopDeviceHandler)

	// device_pattern - Execute vibration/contraction patterns
	mcpServer.AddTool(mcp.NewTool("device_pattern",
		mcp.WithDescription("Executes a pattern sequence on the device. Each step specifies intensity and duration. Supports both vibration and linear patterns."),
		mcp.WithNumber("id",
			mcp.Required(),
			mcp.Description("Device ID to control, sourced from `/devices`"),
			mcp.Pattern(regexInt),
		),
		mcp.WithString("pattern_type",
			mcp.Required(),
			mcp.Description("Type of pattern: 'vibrate' for vibration motor, 'linear' for linear actuator"),
		),
		mcp.WithArray("pattern",
			mcp.Required(),
			mcp.Description("Array of pattern steps. Each step is [intensity (0.0-1.0), duration_ms]. Example: [[0.5, 200], [1.0, 300], [0.0, 100]]"),
		),
		mcp.WithNumber("actuator",
			mcp.Description("Motor/actuator number, defaults to 0"),
			mcp.Pattern(regexInt),
		),
	), patternDeviceHandler)

	// device_read_sensor - Read sensor data (battery, rssi)
	mcpServer.AddTool(mcp.NewTool("device_read_sensor",
		mcp.WithDescription("Reads sensor data from the device. Supported sensors: 'battery' (charge level 0.0-1.0), 'rssi' (signal strength in dB)"),
		mcp.WithNumber("id",
			mcp.Required(),
			mcp.Description("Device ID to query, sourced from `/devices`"),
			mcp.Pattern(regexInt),
		),
		mcp.WithString("sensor_type",
			mcp.Required(),
			mcp.Description("Type of sensor to read: 'battery' or 'rssi'"),
		),
	), readSensorHandler)

	return nil
}

type RssiResponse struct {
	RssiLevel float64 `json:"rssi_level"`
}

type BatteryResponse struct {
	BatteryLevel float64 `json:"battery_level"`
}

///////////////////////////////////////////////////////////////////////////////

func getDeviceListHandler(ctx context.Context, request mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
	if bpManager == nil {
		return nil, fmt.Errorf("Buttplug manager not initialized")
	}

	devices := bpManager.GetDeviceManager().Devices()

	jbytes, err := json.Marshal(devices)
	if err != nil {
		return nil, fmt.Errorf("failed to json.Marshal devices: %w", err)
	}

	return []mcp.ResourceContents{
		mcp.TextResourceContents{
			URI:      "/devices",
			MIMEType: "application/json",
			Text:     string(jbytes),
		},
	}, nil
}

func getDeviceInfoHandler(ctx context.Context, request mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
	ctrl, err := controllerFromPattern(request, "/device/:id")
	if err != nil {
		return nil, fmt.Errorf("failed to extract controller: %w", err)
	}

	jbytes, err := json.Marshal(ctrl.Device)
	if err != nil {
		return nil, fmt.Errorf("failed to json.Marshal devices: %w", err)
	}

	return []mcp.ResourceContents{
		mcp.TextResourceContents{
			URI:      request.Params.URI,
			MIMEType: "application/json",
			Text:     string(jbytes),
		},
	}, nil
}

func getDeviceRssiHandler(ctx context.Context, request mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
	ctrl, err := controllerFromPattern(request, "/device/:id/rssi")
	if err != nil {
		return nil, fmt.Errorf("failed to extract controller: %w", err)
	}

	rssiLevel, err := ctrl.RSSILevel()
	if err != nil {
		return nil, fmt.Errorf("failed to query rssi: %w", err)
	}

	jbytes, err := json.Marshal(RssiResponse{
		RssiLevel: rssiLevel,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to json.Marshal rssi: %w", err)
	}

	return []mcp.ResourceContents{
		mcp.TextResourceContents{
			URI:      request.Params.URI,
			MIMEType: "application/json",
			Text:     string(jbytes),
		},
	}, nil
}

func getDeviceBatteryHandler(ctx context.Context, request mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
	ctrl, err := controllerFromPattern(request, "/device/:id/battery")
	if err != nil {
		return nil, fmt.Errorf("failed to extract controller: %w", err)
	}

	batteryLevel, err := ctrl.Battery()
	if err != nil {
		return nil, fmt.Errorf("failed to query battery: %w", err)
	}

	jbytes, err := json.Marshal(BatteryResponse{
		BatteryLevel: batteryLevel,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to json.Marshal battery: %w", err)
	}

	return []mcp.ResourceContents{
		mcp.TextResourceContents{
			URI:      request.Params.URI,
			MIMEType: "application/json",
			Text:     string(jbytes),
		},
	}, nil
}

func vibrateDeviceHandler(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var deviceID, motorID int
	var strength float64
	var err error

	if deviceID, err = request.RequireInt("id"); err != nil {
		return nil, fmt.Errorf("id must be set %w", err)
	}
	if strength, err = request.RequireFloat("strength"); err != nil {
		return nil, fmt.Errorf("strength must be set %w", err)
	}
	if motorID, err = request.RequireInt("motor"); err != nil {
		motorID = 0 // it's OK, it's optional and we default to 0
	}

	ctrl := bpManager.GetDeviceManager().Controller(
		bpManager.GetConnection(),
		buttplug.DeviceIndex(deviceID))
	if ctrl == nil {
		return nil, fmt.Errorf("Device %d not found", deviceID)
	}

	// var form struct {
	// 	Motor    int     `json:"motor"` // default 0
	// 	Strength float64 `json:"strength,required"`
	// }

	err = ctrl.Vibrate(map[int]float64{
		motorID: strength,
	})
	if err != nil {
		return nil, fmt.Errorf("Vibrate on device %d failed: %w", deviceID, err)
	}

	return mcp.NewToolResultText(`{ "success": true }`), nil
}

// DeviceCapabilities describes all actuators and sensors available on a device
type DeviceCapabilities struct {
	DeviceID   int                    `json:"device_id"`
	DeviceName string                 `json:"device_name"`
	Vibrators  *ActuatorCapability    `json:"vibrators,omitempty"`
	Linear     *ActuatorCapability    `json:"linear_actuators,omitempty"`
	Rotators   *ActuatorCapability    `json:"rotators,omitempty"`
	Sensors    []string               `json:"sensors"`
	RawMessage map[string]interface{} `json:"raw_capabilities,omitempty"`
}

type ActuatorCapability struct {
	Count     int   `json:"count"`
	StepCount []int `json:"step_count,omitempty"`
}

func deviceCapabilitiesHandler(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	deviceID, err := request.RequireInt("id")
	if err != nil {
		return nil, fmt.Errorf("id must be set: %w", err)
	}

	ctrl := bpManager.GetDeviceManager().Controller(
		bpManager.GetConnection(),
		buttplug.DeviceIndex(deviceID))
	if ctrl == nil {
		return nil, fmt.Errorf("Device %d not found", deviceID)
	}

	caps := DeviceCapabilities{
		DeviceID:   deviceID,
		DeviceName: string(ctrl.Device.Name),
		Sensors:    []string{},
	}

	// Check for vibration support
	if vibrateAttrs, ok := ctrl.Device.Messages[buttplug.VibrateCmdMessage]; ok {
		vibCap := &ActuatorCapability{}
		if vibrateAttrs.FeatureCount != nil {
			vibCap.Count = int(*vibrateAttrs.FeatureCount)
		}
		if vibrateAttrs.StepCount != nil {
			vibCap.StepCount = *vibrateAttrs.StepCount
		}
		caps.Vibrators = vibCap
	}

	// Check for linear actuator support
	if linearAttrs, ok := ctrl.Device.Messages[buttplug.LinearCmdMessage]; ok {
		linCap := &ActuatorCapability{}
		if linearAttrs.FeatureCount != nil {
			linCap.Count = int(*linearAttrs.FeatureCount)
		}
		if linearAttrs.StepCount != nil {
			linCap.StepCount = *linearAttrs.StepCount
		}
		caps.Linear = linCap
	}

	// Check for rotator support
	if rotateAttrs, ok := ctrl.Device.Messages[buttplug.RotateCmdMessage]; ok {
		rotCap := &ActuatorCapability{}
		if rotateAttrs.FeatureCount != nil {
			rotCap.Count = int(*rotateAttrs.FeatureCount)
		}
		if rotateAttrs.StepCount != nil {
			rotCap.StepCount = *rotateAttrs.StepCount
		}
		caps.Rotators = rotCap
	}

	// Add available sensors
	if _, ok := ctrl.Device.Messages[buttplug.BatteryLevelCmdMessage]; ok {
		caps.Sensors = append(caps.Sensors, "battery")
	}
	if _, ok := ctrl.Device.Messages[buttplug.RSSILevelCmdMessage]; ok {
		caps.Sensors = append(caps.Sensors, "rssi")
	}

	jbytes, err := json.Marshal(caps)
	if err != nil {
		return nil, fmt.Errorf("failed to json.Marshal capabilities: %w", err)
	}

	return mcp.NewToolResultText(string(jbytes)), nil
}

func linearDeviceHandler(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var deviceID, actuatorID int
	var position float64
	var durationMs int
	var err error

	if deviceID, err = request.RequireInt("id"); err != nil {
		return nil, fmt.Errorf("id must be set: %w", err)
	}
	if position, err = request.RequireFloat("position"); err != nil {
		return nil, fmt.Errorf("position must be set: %w", err)
	}
	if durationMs, err = request.RequireInt("duration_ms"); err != nil {
		return nil, fmt.Errorf("duration_ms must be set: %w", err)
	}
	if actuatorID, err = request.RequireInt("actuator"); err != nil {
		actuatorID = 0 // optional, default to 0
	}

	ctrl := bpManager.GetDeviceManager().Controller(
		bpManager.GetConnection(),
		buttplug.DeviceIndex(deviceID))
	if ctrl == nil {
		return nil, fmt.Errorf("Device %d not found", deviceID)
	}

	// Check if device supports linear commands
	if _, ok := ctrl.Device.Messages[buttplug.LinearCmdMessage]; !ok {
		return nil, fmt.Errorf("Device %d does not support linear actuator control", deviceID)
	}

	err = ctrl.Linear(map[int]device.Vector{
		actuatorID: {
			Duration: time.Duration(durationMs) * time.Millisecond,
			Position: position,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("Linear command on device %d failed: %w", deviceID, err)
	}

	return mcp.NewToolResultText(fmt.Sprintf(`{ "success": true, "position": %.2f, "duration_ms": %d }`, position, durationMs)), nil
}

func rotateDeviceHandler(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var deviceID, rotatorID int
	var speed float64
	var clockwise bool
	var err error

	if deviceID, err = request.RequireInt("id"); err != nil {
		return nil, fmt.Errorf("id must be set: %w", err)
	}
	if speed, err = request.RequireFloat("speed"); err != nil {
		return nil, fmt.Errorf("speed must be set: %w", err)
	}

	// Handle optional clockwise parameter - default to true
	clockwise = true
	args := request.GetArguments()
	if cwVal, ok := args["clockwise"]; ok {
		if cw, ok := cwVal.(bool); ok {
			clockwise = cw
		}
	}

	if rotatorID, err = request.RequireInt("rotator"); err != nil {
		rotatorID = 0 // optional, default to 0
	}

	ctrl := bpManager.GetDeviceManager().Controller(
		bpManager.GetConnection(),
		buttplug.DeviceIndex(deviceID))
	if ctrl == nil {
		return nil, fmt.Errorf("Device %d not found", deviceID)
	}

	// Check if device supports rotate commands
	if _, ok := ctrl.Device.Messages[buttplug.RotateCmdMessage]; !ok {
		return nil, fmt.Errorf("Device %d does not support rotation control", deviceID)
	}

	err = ctrl.Rotate(map[int]device.Rotation{
		rotatorID: {
			Speed:     speed,
			Clockwise: clockwise,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("Rotate command on device %d failed: %w", deviceID, err)
	}

	return mcp.NewToolResultText(fmt.Sprintf(`{ "success": true, "speed": %.2f, "clockwise": %t }`, speed, clockwise)), nil
}

func stopDeviceHandler(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	deviceID, err := request.RequireInt("id")
	if err != nil {
		return nil, fmt.Errorf("id must be set: %w", err)
	}

	ctrl := bpManager.GetDeviceManager().Controller(
		bpManager.GetConnection(),
		buttplug.DeviceIndex(deviceID))
	if ctrl == nil {
		return nil, fmt.Errorf("Device %d not found", deviceID)
	}

	err = ctrl.Stop()
	if err != nil {
		return nil, fmt.Errorf("Stop command on device %d failed: %w", deviceID, err)
	}

	return mcp.NewToolResultText(`{ "success": true, "action": "stopped" }`), nil
}

func patternDeviceHandler(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var deviceID, actuatorID int
	var patternType string
	var err error

	if deviceID, err = request.RequireInt("id"); err != nil {
		return nil, fmt.Errorf("id must be set: %w", err)
	}

	args := request.GetArguments()

	patternTypeVal, ok := args["pattern_type"]
	if !ok {
		return nil, fmt.Errorf("pattern_type must be set")
	}
	patternType, ok = patternTypeVal.(string)
	if !ok {
		return nil, fmt.Errorf("pattern_type must be a string")
	}

	patternVal, ok := args["pattern"]
	if !ok {
		return nil, fmt.Errorf("pattern must be set")
	}

	if actuatorID, err = request.RequireInt("actuator"); err != nil {
		actuatorID = 0 // optional, default to 0
	}

	ctrl := bpManager.GetDeviceManager().Controller(
		bpManager.GetConnection(),
		buttplug.DeviceIndex(deviceID))
	if ctrl == nil {
		return nil, fmt.Errorf("Device %d not found", deviceID)
	}

	// Parse pattern array: [[intensity, duration_ms], ...]
	patternArr, ok := patternVal.([]interface{})
	if !ok {
		return nil, fmt.Errorf("pattern must be an array")
	}

	stepsExecuted := 0

	for i, step := range patternArr {
		stepArr, ok := step.([]interface{})
		if !ok || len(stepArr) < 2 {
			return nil, fmt.Errorf("pattern step %d must be [intensity, duration_ms]", i)
		}

		intensity, ok := stepArr[0].(float64)
		if !ok {
			return nil, fmt.Errorf("pattern step %d intensity must be a number", i)
		}

		durationMs, ok := stepArr[1].(float64)
		if !ok {
			return nil, fmt.Errorf("pattern step %d duration_ms must be a number", i)
		}

		switch patternType {
		case "vibrate":
			if _, ok := ctrl.Device.Messages[buttplug.VibrateCmdMessage]; !ok {
				return nil, fmt.Errorf("Device %d does not support vibration", deviceID)
			}
			err = ctrl.Vibrate(map[int]float64{actuatorID: intensity})
		case "linear":
			if _, ok := ctrl.Device.Messages[buttplug.LinearCmdMessage]; !ok {
				return nil, fmt.Errorf("Device %d does not support linear actuator control", deviceID)
			}
			err = ctrl.Linear(map[int]device.Vector{
				actuatorID: {
					Duration: time.Duration(durationMs) * time.Millisecond,
					Position: intensity,
				},
			})
		default:
			return nil, fmt.Errorf("unknown pattern_type: %s (use 'vibrate' or 'linear')", patternType)
		}

		if err != nil {
			return nil, fmt.Errorf("pattern step %d failed: %w", i, err)
		}

		stepsExecuted++

		// Wait for duration before next step (for vibrate patterns)
		if patternType == "vibrate" && durationMs > 0 {
			time.Sleep(time.Duration(durationMs) * time.Millisecond)
		}
	}

	return mcp.NewToolResultText(fmt.Sprintf(`{ "success": true, "steps_executed": %d, "pattern_type": "%s" }`, stepsExecuted, patternType)), nil
}

type SensorReading struct {
	SensorType string  `json:"sensor_type"`
	Value      float64 `json:"value"`
	Unit       string  `json:"unit"`
	Timestamp  string  `json:"timestamp"`
}

func readSensorHandler(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	deviceID, err := request.RequireInt("id")
	if err != nil {
		return nil, fmt.Errorf("id must be set: %w", err)
	}

	args := request.GetArguments()
	sensorTypeVal, ok := args["sensor_type"]
	if !ok {
		return nil, fmt.Errorf("sensor_type must be set")
	}
	sensorType, ok := sensorTypeVal.(string)
	if !ok {
		return nil, fmt.Errorf("sensor_type must be a string")
	}

	ctrl := bpManager.GetDeviceManager().Controller(
		bpManager.GetConnection(),
		buttplug.DeviceIndex(deviceID))
	if ctrl == nil {
		return nil, fmt.Errorf("Device %d not found", deviceID)
	}

	reading := SensorReading{
		SensorType: sensorType,
		Timestamp:  time.Now().UTC().Format(time.RFC3339),
	}

	switch sensorType {
	case "battery":
		if _, ok := ctrl.Device.Messages[buttplug.BatteryLevelCmdMessage]; !ok {
			return nil, fmt.Errorf("Device %d does not support battery level reading", deviceID)
		}
		level, err := ctrl.Battery()
		if err != nil {
			return nil, fmt.Errorf("failed to read battery: %w", err)
		}
		reading.Value = level
		reading.Unit = "ratio (0.0-1.0)"

	case "rssi":
		if _, ok := ctrl.Device.Messages[buttplug.RSSILevelCmdMessage]; !ok {
			return nil, fmt.Errorf("Device %d does not support RSSI level reading", deviceID)
		}
		level, err := ctrl.RSSILevel()
		if err != nil {
			return nil, fmt.Errorf("failed to read RSSI: %w", err)
		}
		reading.Value = level
		reading.Unit = "dB"

	default:
		return nil, fmt.Errorf("unknown sensor_type: %s (supported: 'battery', 'rssi')", sensorType)
	}

	jbytes, err := json.Marshal(reading)
	if err != nil {
		return nil, fmt.Errorf("failed to json.Marshal sensor reading: %w", err)
	}

	return mcp.NewToolResultText(string(jbytes)), nil
}

///////////////////////////////////////////////////////////////////////////////

// controllerFromPattern gets the device's controller from the request. It
// writes the error directly into the given response writer and returns nil if
// the device cannot be found.
func controllerFromPattern(request mcp.ReadResourceRequest, pattern string) (*device.Controller, error) {
	// Parse URL for analysis
	parsedURL, err := url.Parse(request.Params.URI)
	if err != nil {
		return nil, fmt.Errorf("error parsing uri: %w", err)
	}

	// Extract the ID from the path
	params := extractPattern(pattern, parsedURL.Path)
	deviceIDStr, found := params["id"]
	if !found {
		return nil, fmt.Errorf("Device ID not found in path")
	}

	deviceID, err := strconv.Atoi(deviceIDStr)
	if err != nil {
		return nil, fmt.Errorf("Device ID could not be converted to integer")
	}

	ctrl := bpManager.GetDeviceManager().Controller(bpManager.GetConnection(), buttplug.DeviceIndex(deviceID))
	if ctrl == nil {
		return nil, fmt.Errorf("Device %d not found", deviceID)
	}

	return ctrl, nil
}

///////////////////////////////////////////////////////////////////////////////

// extractPattern scans a path for pattern, putting `:var` into a returned map by name
func extractPattern(pattern string, path string) map[string]string {
	regex := regexp.MustCompile(`:([a-zA-Z0-9]+)`)
	matches := regex.FindAllStringSubmatch(pattern, -1)

	patternRegex := regexp.MustCompile("^" + regex.ReplaceAllString(pattern, "([^/]+)") + "$")
	pathMatches := patternRegex.FindStringSubmatch(path)

	if len(pathMatches) == 0 {
		return nil
	}

	params := make(map[string]string)
	for i, match := range matches {
		params[match[1]] = pathMatches[i+1]
	}

	return params
}
