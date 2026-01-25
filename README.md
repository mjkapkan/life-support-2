# Temperature Monitor

This project is a simple temperature monitoring application written in Go. It reads temperature data from a sensor, stores it, and provides a web interface to view the current temperature and historical data.

## About the Project

The application is designed to run on a resource-constrained device like a router running OpenWrt. It is built to be lightweight and has a low memory footprint.

The key features are:
-   Temperature reading from a DS18B20 sensor using `digitemp`.
-   Rolling average of 30 samples to smooth out temperature fluctuations.
-   Web interface to display the current temperature and historical data.
-   An emulator for development and testing without a physical sensor.
-   Historical data is stored in hourly log files.

## Getting Started

### Prerequisites

-   [Go](https://golang.org/) (version 1.15 or later)
-   `digitemp_DS9097` installed and configured (for real sensor usage).

### Installation

1.  Clone the repository:
    ```sh
    git clone https://github.com/mjkapkan/life-support-2.git
    cd life-support-2
    ```
2.  Install Go dependencies:
    ```sh
    go mod tidy
    ```

## Usage

The application can be run in two modes: with a real sensor or with an emulator.

### Running with the Real Sensor

To run the application with a real sensor, you need to have `digitemp_DS9097` installed and a sensor connected.

```sh
go run main.go emulator.go
```

The application will start a web server on port `8080`.

### Running with the Emulator

For development and testing, you can run the application with an emulator that generates fake temperature data. To enable the emulator, set the `EMULATE_SENSOR` environment variable to `true`.

```sh
EMULATE_SENSOR=true go run main.go emulator.go
```

This will start the web server on port `8080` with emulated data.

## Development

The application is written in Go and consists of two main files:
-   `main.go`: Contains the main application logic, including the web server, temperature reading, and data storage.
-   `emulator.go`: Contains the logic for the temperature emulator.

### Rolling Average

To reduce noise from the sensor, the application uses a rolling average of 30 samples. The `temperatureSamples` slice in `main.go` stores the last 30 readings. With each new reading, the oldest one is removed, and the new one is added. The average of the samples in the slice is then calculated to get the current temperature.

## Testing

The application is designed to be tested with the emulator. To run the application in test mode, use the `EMULATE_SENSOR=true` environment variable as described in the "Running with the Emulator" section.
You can then access the web interface at `http://localhost:8080` to view the emulated temperature data.
