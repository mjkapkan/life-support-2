document.addEventListener('DOMContentLoaded', () => {
    const temperatureDisplay = document.getElementById('temperatureDisplay');
    const lastUpdatedDisplay = document.getElementById('lastUpdated');
    const resolutionRadios = document.querySelectorAll('input[name="resolution"]');
    const startDateInput = document.getElementById('startDate');
    const endDateInput = document.getElementById('endDate');
    const applyDateRangeButton = document.getElementById('applyDateRange');

    // Helper to format a Date object into 'YYYY-MM-DDTHH:mm' in local time
    function formatLocalDateTime(date) {
        const year = date.getFullYear();
        const month = (date.getMonth() + 1).toString().padStart(2, '0');
        const day = date.getDate().toString().padStart(2, '0');
        const hours = date.getHours().toString().padStart(2, '0');
        const minutes = date.getMinutes().toString().padStart(2, '0');
        return `${year}-${month}-${day}T${hours}:${minutes}`;
    }

    // Chart.js setup
    const ctx = document.getElementById('temperatureChart').getContext('2d');
    const temperatureChart = new Chart(ctx, {
        type: 'line',
        data: {
            labels: [],
            datasets: [{
                label: 'Temperature (°C)',
                data: [],
                borderColor: 'rgb(75, 192, 192)',
                tension: 0.1,
                fill: false
            }]
        },
        options: {
            responsive: true,
            maintainAspectRatio: false,
            scales: {
                x: {
                    type: 'time',
                    time: {
                        unit: 'minute', // Will be updated dynamically by frontend logic
                        parser: 'iso' // Data from backend is ISO format UTC
                    },
                    adapters: {
                        date: {
                            zone: 'UTC' 
                        }
                    },
                    title: {
                        display: true,
                        text: 'Time'
                    }
                },
                y: {
                    title: {
                        display: true,
                        text: 'Temperature (°C)'
                    }
                }
            },
            plugins: {
                tooltip: {
                    callbacks: {
                        title: function(context) {
                            return new Date(context[0].parsed.x).toLocaleString();
                        }
                    }
                }
            }
        }
    });

    async function fetchTemperature() {
        try {
            const response = await fetch('/api/temperature');
            if (!response.ok) {
                throw new Error(`HTTP error! status: ${response.status}`);
            }
            const data = await response.json();
            if (data && data.error) {
                 throw new Error(data.error);
            }
            if (data && typeof data.temperature === 'number') {
                temperatureDisplay.textContent = data.temperature.toFixed(1);
                lastUpdatedDisplay.textContent = `Last updated: ${new Date().toLocaleTimeString()}`;
                temperatureDisplay.classList.remove('text-danger');
            } else {
                throw new Error('Invalid temperature data received.');
            }
        } catch (error) {
            console.error('Failed to fetch current temperature:', error);
            temperatureDisplay.textContent = 'Err';
            temperatureDisplay.classList.add('text-danger');
            lastUpdatedDisplay.textContent = `Last updated: ${new Date().toLocaleTimeString()} (Error: ${error.message})`;
        }
    }

    async function fetchAndRenderHistory(fromResolutionButton = false) { // Add new parameter
        let startTime;
        let endTime;
        let apiResolution;
        let chartTimeUnit;

        // If a resolution button was clicked, clear custom range inputs
        if (fromResolutionButton) {
            startDateInput.value = '';
            endDateInput.value = '';
        }

        // Check if custom date range is provided
        if (startDateInput.value && endDateInput.value) {
            startTime = new Date(startDateInput.value);
            endTime = new Date(endDateInput.value);
            
            // When custom range is used, API resolution is determined by the selected radio button
            const selectedFrontendResolution = document.querySelector('input[name="resolution"]:checked').value;
            switch (selectedFrontendResolution) {
                case 'minute': chartTimeUnit = 'minute'; apiResolution = 'minute'; break; // Backend does 3-min for 'minute'
                case 'hour': chartTimeUnit = 'minute'; apiResolution = 'minute'; break; // Hour button now sends 'minute' to API
                case 'day': chartTimeUnit = 'hour'; apiResolution = 'hour'; break; // Day button now sends 'hour' to API
                case 'month': chartTimeUnit = 'day'; apiResolution = 'day'; break; // Month button now sends 'day' to API
                default: chartTimeUnit = 'minute'; apiResolution = 'minute'; break;
            }

        } else {
            // Use default ranges based on selected resolution
            const selectedFrontendResolution = document.querySelector('input[name="resolution"]:checked').value;
            endTime = new Date(); // Always current time
            startTime = new Date();
            apiResolution = selectedFrontendResolution; // Default API resolution for granularity
            chartTimeUnit = 'minute'; // Default Chart.js display unit

            switch (selectedFrontendResolution) {
                case 'minute': // Last 60 minutes, 3-min granularity
                    startTime.setMinutes(endTime.getMinutes() - 60);
                    chartTimeUnit = 'minute';
                    apiResolution = 'minute'; // Backend will handle 3-min aggregation for 'minute'
                    break;
                case 'hour': // Last 24 hours, minute granularity
                    startTime.setHours(endTime.getHours() - 24);
                    chartTimeUnit = 'minute'; // Chart unit for hour view is minute
                    apiResolution = 'minute'; // Backend aggregates by 3 minutes for this range
                    break;
                case 'day': // Last 7 days, hour granularity
                    startTime.setDate(endTime.getDate() - 7);
                    chartTimeUnit = 'hour';
                    apiResolution = 'hour'; // Backend aggregates by hour for this range
                    break;
                case 'month': // Last month (approx 30 days), day granularity
                    startTime.setMonth(endTime.getMonth() - 1); // Set to 1 month ago
                    chartTimeUnit = 'day';
                    apiResolution = 'day'; // Backend aggregates by day for this range
                    break;
                default: // Default to last hour, minute granularity
                    startTime.setHours(endTime.getHours() - 1);
                    chartTimeUnit = 'minute';
                    apiResolution = 'minute';
            }
            // Pre-fill date inputs with the default range for better UX
            startDateInput.value = formatLocalDateTime(startTime);
            endDateInput.value = formatLocalDateTime(endTime);
        }

        // Apply dynamic chart time unit
        temperatureChart.options.scales.x.time.unit = chartTimeUnit;


        // Ensure dates are sent as ISO strings (UTC)
        const url = `/api/history?resolution=${apiResolution}&start=${startTime.toISOString()}&end=${endTime.toISOString()}`;

        try {
            const response = await fetch(url);
            if (!response.ok) {
                throw new Error(`HTTP error! status: ${response.status}`);
            }
            const historyData = await response.json();
            
            if (historyData && historyData.error) {
                throw new Error(historyData.error);
            }

            const labels = historyData.map(d => new Date(d.timestamp * 1000)); // Timestamps are UTC
            const data = historyData.map(d => d.temperature);

            temperatureChart.data.labels = labels;
            temperatureChart.data.datasets[0].data = data;
            temperatureChart.update();

        } catch (error) {
            console.error('Failed to fetch history data:', error);
            // Optionally display an error message on the chart
        }
    }

    // Initial fetch for current temperature and history
    fetchTemperature();
    fetchAndRenderHistory(); // Call once immediately

    // Fetch current temperature every 10 seconds (matches backend ticker)
    setInterval(fetchTemperature, 10000);
    // Fetch and render history every 30 seconds
    setInterval(fetchAndRenderHistory, 30000);

    // Add event listeners for resolution changes
    resolutionRadios.forEach(radio => {
        radio.addEventListener('change', () => fetchAndRenderHistory(true)); // Pass true when resolution button clicked
    });

    // Add event listener for custom date range application
    applyDateRangeButton.addEventListener('click', () => fetchAndRenderHistory(false)); // Pass false when apply button clicked

    // Set initial default date range values on load
    // This is now handled within fetchAndRenderHistory to ensure consistency with resolution defaults
    // However, we call it here to pre-populate for initial UX
    const initialEndTime = new Date();
    const initialStartTime = new Date(initialEndTime);
    initialStartTime.setHours(initialStartTime.getHours() - 1); // Default to last hour for initial minute view
    startDateInput.value = formatLocalDateTime(initialStartTime);
    endDateInput.value = formatLocalDateTime(initialEndTime);
});
