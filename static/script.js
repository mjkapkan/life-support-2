document.addEventListener('DOMContentLoaded', () => {
    // --- Elements ---
    const temperatureDisplay = document.getElementById('temperatureDisplay');
    const lastUpdatedDisplay = document.getElementById('lastUpdated');
    const connectionStatus = document.getElementById('connectionStatus');
    const resolutionRadios = document.querySelectorAll('input[name="resolution"]');
    const startDateInput = document.getElementById('startDate');
    const endDateInput = document.getElementById('endDate');
    const applyDateRangeButton = document.getElementById('applyDateRange');
    const themeToggleBtn = document.getElementById('themeToggle');
    const themeIcon = document.getElementById('themeIcon');

    // --- Chart Instance ---
    let temperatureChart;

    // --- Cookie Helpers ---
    function setCookie(name, value, days) {
        let expires = "";
        if (days) {
            const date = new Date();
            date.setTime(date.getTime() + (days * 24 * 60 * 60 * 1000));
            expires = "; expires=" + date.toUTCString();
        }
        document.cookie = name + "=" + (value || "") + expires + "; path=/; SameSite=Lax";
    }

    function getCookie(name) {
        const nameEQ = name + "=";
        const ca = document.cookie.split(';');
        for (let i = 0; i < ca.length; i++) {
            let c = ca[i];
            while (c.charAt(0) === ' ') c = c.substring(1, c.length);
            if (c.indexOf(nameEQ) === 0) return c.substring(nameEQ.length, c.length);
        }
        return null;
    }

    // --- Theme Logic ---
    function applyTheme(theme) {
        const html = document.documentElement;
        
        // Update HTML attributes for CSS Variables AND Bootstrap 5 mode
        html.setAttribute('data-theme', theme);
        html.setAttribute('data-bs-theme', theme); 
        
        // Update Icon
        if (theme === 'dark') {
            themeIcon.className = 'bi bi-sun-fill';
        } else {
            themeIcon.className = 'bi bi-moon-stars-fill';
        }

        // Update Chart Colors dynamically
        updateChartTheme(theme);
        
        // Save to cookie
        setCookie('user_theme', theme, 365);
    }

    function toggleTheme() {
        const currentTheme = document.documentElement.getAttribute('data-theme');
        const newTheme = currentTheme === 'dark' ? 'light' : 'dark';
        applyTheme(newTheme);
    }

    function initTheme() {
        const savedTheme = getCookie('user_theme');
        
        if (savedTheme) {
            applyTheme(savedTheme);
        } else {
            // Check system preference
            if (window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches) {
                applyTheme('dark');
            } else {
                applyTheme('light');
            }
        }
    }

    // --- Chart Setup & Styling ---
    function getChartColors(theme) {
        const isDark = theme === 'dark';
        return {
            grid: isDark ? 'rgba(255, 255, 255, 0.1)' : 'rgba(0, 0, 0, 0.05)',
            text: isDark ? '#98989d' : '#8e8e93',
            tooltipBg: isDark ? '#2c2c2e' : '#ffffff',
            tooltipText: isDark ? '#ffffff' : '#000000',
            borderColor: '#007aff'
        };
    }

    function updateChartTheme(theme) {
        if (!temperatureChart) return;
        
        const colors = getChartColors(theme);
        
        // Update Scales
        temperatureChart.options.scales.x.ticks.color = colors.text;
        temperatureChart.options.scales.y.grid.color = colors.grid;
        temperatureChart.options.scales.y.ticks.color = colors.text;
        
        // Update Tooltips
        temperatureChart.options.plugins.tooltip.backgroundColor = colors.tooltipBg;
        temperatureChart.options.plugins.tooltip.titleColor = colors.tooltipText;
        temperatureChart.options.plugins.tooltip.bodyColor = colors.tooltipText;

        temperatureChart.update('none'); // Update without animation for theme switch
    }

    function initChart() {
        const ctx = document.getElementById('temperatureChart').getContext('2d');
        const currentTheme = document.documentElement.getAttribute('data-theme') || 'light';
        const colors = getChartColors(currentTheme);

        // Gradient
        const gradient = ctx.createLinearGradient(0, 0, 0, 400);
        gradient.addColorStop(0, 'rgba(0, 122, 255, 0.5)');
        gradient.addColorStop(1, 'rgba(0, 122, 255, 0.0)');

        temperatureChart = new Chart(ctx, {
            type: 'line',
            data: {
                labels: [],
                datasets: [{
                    label: 'Temperature',
                    data: [],
                    borderColor: colors.borderColor,
                    backgroundColor: gradient,
                    borderWidth: 2,
                    pointRadius: 0,
                    pointHoverRadius: 4,
                    tension: 0.4,
                    fill: true
                }]
            },
            options: {
                responsive: true,
                maintainAspectRatio: false,
                interaction: { mode: 'index', intersect: false },
                plugins: {
                    legend: { display: false },
                    tooltip: {
                        backgroundColor: colors.tooltipBg,
                        titleColor: colors.tooltipText,
                        bodyColor: colors.tooltipText,
                        borderColor: 'rgba(0,0,0,0.1)',
                        borderWidth: 1,
                        padding: 10,
                        callbacks: {
                            title: function(context) {
                                return new Date(context[0].parsed.x).toLocaleString(undefined, {
                                    month: 'short', day: 'numeric', hour: '2-digit', minute:'2-digit'
                                });
                            },
                            label: function(context) {
                                return ` ${context.parsed.y.toFixed(1)} °C`;
                            }
                        }
                    }
                },
                scales: {
                    x: {
                        type: 'time',
                        time: { unit: 'minute', parser: 'iso' },
                        adapters: { date: { zone: 'UTC' } },
                        grid: { display: false },
                        ticks: { color: colors.text, maxRotation: 0, autoSkip: true, maxTicksLimit: 4 },
                        border: { display: false }
                    },
                    y: {
                        position: 'right',
                        grid: { color: colors.grid, borderDash: [5, 5] },
                        ticks: { color: colors.text },
                        border: { display: false }
                    }
                }
            }
        });
    }


    // --- Core Logic (API Calls) ---
    // Helper to format Date
    function formatLocalDateTime(date) {
        const year = date.getFullYear();
        const month = (date.getMonth() + 1).toString().padStart(2, '0');
        const day = date.getDate().toString().padStart(2, '0');
        const hours = date.getHours().toString().padStart(2, '0');
        const minutes = date.getMinutes().toString().padStart(2, '0');
        return `${year}-${month}-${day}T${hours}:${minutes}`;
    }

    async function fetchTemperature() {
        try {
            const response = await fetch('/api/temperature');
            if (!response.ok) throw new Error(`HTTP ${response.status}`);
            const data = await response.json();
            
            if (data && typeof data.temperature === 'number') {
                temperatureDisplay.textContent = data.temperature.toFixed(1);
                lastUpdatedDisplay.textContent = `Updated ${new Date().toLocaleTimeString([], {hour: '2-digit', minute:'2-digit'})}`;
                temperatureDisplay.classList.remove('text-danger');
                if(connectionStatus) {
                    connectionStatus.className = "badge bg-success bg-opacity-10 text-success rounded-pill px-2 mt-1";
                    connectionStatus.textContent = "Live";
                }
            }
        } catch (error) {
            console.error('Fetch error:', error);
            if(connectionStatus) {
                connectionStatus.className = "badge bg-danger bg-opacity-10 text-danger rounded-pill px-2 mt-1";
                connectionStatus.textContent = "Offline";
            }
        }
    }

    async function fetchAndRenderHistory(fromResolutionButton = false) {
        let startTime, endTime, apiResolution, chartTimeUnit;

        if (fromResolutionButton) {
            startDateInput.value = '';
            endDateInput.value = '';
            // Collapse toggle logic for better UX
            const collapseElement = document.getElementById('customDateCollapse');
            if (collapseElement && collapseElement.classList.contains('show')) {
                 const bsCollapse = bootstrap.Collapse.getInstance(collapseElement);
                 if(bsCollapse) bsCollapse.hide();
            }
        }

        if (startDateInput.value && endDateInput.value) {
            startTime = new Date(startDateInput.value);
            endTime = new Date(endDateInput.value);
            const selectedRes = document.querySelector('input[name="resolution"]:checked').value;
            // Map original logic
            switch (selectedRes) {
                case 'minute': chartTimeUnit = 'minute'; apiResolution = 'minute'; break;
                case 'hour': chartTimeUnit = 'minute'; apiResolution = 'minute'; break;
                case 'day': chartTimeUnit = 'hour'; apiResolution = 'hour'; break;
                case 'month': chartTimeUnit = 'day'; apiResolution = 'day'; break;
                default: chartTimeUnit = 'minute'; apiResolution = 'minute'; break;
            }
        } else {
            const selectedRes = document.querySelector('input[name="resolution"]:checked').value;
            endTime = new Date();
            startTime = new Date();
            apiResolution = selectedRes;

            switch (selectedRes) {
                case 'minute': startTime.setMinutes(endTime.getMinutes() - 60); chartTimeUnit = 'minute'; apiResolution = 'minute'; break;
                case 'hour': startTime.setHours(endTime.getHours() - 24); chartTimeUnit = 'hour'; apiResolution = 'minute'; break;
                case 'day': startTime.setDate(endTime.getDate() - 7); chartTimeUnit = 'day'; apiResolution = 'hour'; break;
                case 'month': startTime.setMonth(endTime.getMonth() - 1); chartTimeUnit = 'day'; apiResolution = 'day'; break;
            }
            startDateInput.value = formatLocalDateTime(startTime);
            endDateInput.value = formatLocalDateTime(endTime);
        }

        temperatureChart.options.scales.x.min = startTime.valueOf();
        temperatureChart.options.scales.x.max = endTime.valueOf();
        temperatureChart.options.scales.x.time.unit = chartTimeUnit;

        const url = `/api/history?resolution=${apiResolution}&start=${startTime.toISOString()}&end=${endTime.toISOString()}`;

        try {
            const response = await fetch(url);
            if (!response.ok) throw new Error(`HTTP ${response.status}`);
            const historyData = await response.json();

            const data = historyData.map(d => ({x: d.timestamp * 1000, y: d.temperature}));

            temperatureChart.data.labels = []; // clear the labels
            temperatureChart.data.datasets[0].data = data;
            temperatureChart.update();
        } catch (error) {
            console.error('History error:', error);
        }
    }

    // --- Initialization ---
    initTheme(); // Must run before chart init to set correct colors
    initChart();
    
    // Event Listeners
    themeToggleBtn.addEventListener('click', toggleTheme);
    
    resolutionRadios.forEach(radio => {
        radio.addEventListener('change', () => fetchAndRenderHistory(true));
    });
    applyDateRangeButton.addEventListener('click', () => fetchAndRenderHistory(false));

    // Loops
    fetchTemperature();
    fetchAndRenderHistory();
    setInterval(fetchTemperature, 10000);
    setInterval(fetchAndRenderHistory, 30000);
});